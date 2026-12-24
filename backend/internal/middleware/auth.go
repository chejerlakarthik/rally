package middleware

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
)

type Auth0Config struct {
	Domain   string
	Audience string
}

// extractBearerToken pulls the raw token out of the Authorization header.
func extractBearerToken(c *gin.Context) (string, error) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		return "", errors.New("Authorization header required")
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")
	if tokenString == authHeader {
		return "", errors.New("Bearer token required")
	}

	return tokenString, nil
}

// ValidateToken verifies an Auth0 access token's signature, audience and issuer,
// returning its claims. It performs no database access.
func ValidateToken(config Auth0Config, tokenString string) (jwt.MapClaims, error) {
	// Parse token without validation first to get the kid
	unverifiedToken, _, err := jwt.NewParser().ParseUnverified(tokenString, jwt.MapClaims{})
	if err != nil {
		return nil, errors.New("Invalid token format")
	}

	kid, ok := unverifiedToken.Header["kid"].(string)
	if !ok {
		return nil, errors.New("Token missing key ID")
	}

	jwks, err := auth0Keys.keySet(config.Domain, kid)
	if err != nil {
		// Log the actual error for debugging; don't leak it to the caller.
		log.Printf("JWKS fetch error: %v", err)
		return nil, errJWKSUnavailable
	}

	certPEM, err := getKeyFromJWKS(jwks, kid)
	if err != nil {
		return nil, errors.New("Unable to find key")
	}

	cert, err := jwt.ParseRSAPublicKeyFromPEM([]byte(certPEM))
	if err != nil {
		return nil, errors.New("Invalid certificate")
	}

	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return cert, nil
	}, jwt.WithAudience(config.Audience), jwt.WithIssuer(fmt.Sprintf("https://%s/", config.Domain)), jwt.WithExpirationRequired())

	if err != nil || !token.Valid {
		return nil, errors.New("Invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("Invalid claims")
	}

	return claims, nil
}

// errJWKSUnavailable signals an infrastructure failure rather than a bad token.
var errJWKSUnavailable = errors.New("Failed to verify token")

// authenticate validates the bearer token and records the verified subject and raw
// token on the context. It never advances the handler chain, so middlewares can
// share it and each keep sole ownership of their own c.Next().
func authenticate(c *gin.Context, config Auth0Config) (int, error) {
	tokenString, err := extractBearerToken(c)
	if err != nil {
		return http.StatusUnauthorized, err
	}

	claims, err := ValidateToken(config, tokenString)
	if err != nil {
		if errors.Is(err, errJWKSUnavailable) {
			return http.StatusInternalServerError, err
		}
		return http.StatusUnauthorized, err
	}

	sub, _ := claims["sub"].(string)
	if sub == "" {
		return http.StatusUnauthorized, errors.New("Token missing subject")
	}

	c.Set("auth0ID", sub)
	c.Set("accessToken", tokenString)

	return 0, nil
}

// abortWithAuthError renders the failure from authenticate and stops the chain.
func abortWithAuthError(c *gin.Context, status int, err error) {
	c.JSON(status, gin.H{"error": err.Error()})
	c.Abort()
}

// RequireValidToken validates the Auth0 access token and stores the verified subject
// and raw token on the context. Unlike AuthMiddleware it does NOT require a matching
// user row, so it can guard registration endpoints where the row does not exist yet.
func RequireValidToken(config Auth0Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		if status, err := authenticate(c, config); err != nil {
			abortWithAuthError(c, status, err)
			return
		}

		c.Next()
	}
}

// AuthMiddleware validates JWT tokens from Auth0 and loads the matching user.
func AuthMiddleware(config Auth0Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		if status, err := authenticate(c, config); err != nil {
			abortWithAuthError(c, status, err)
			return
		}

		// Get user from database
		var user models.User
		result := database.DB.Where("auth0_id = ?", c.GetString("auth0ID")).First(&user)
		if result.Error != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found. Please complete registration."})
			c.Abort()
			return
		}

		// Store user in context
		c.Set("user", &user)
		c.Set("userID", user.ID)

		c.Next()
	}
}

// GetAuth0IDFromContext returns the verified Auth0 subject for the request.
func GetAuth0IDFromContext(c *gin.Context) (string, error) {
	sub := c.GetString("auth0ID")
	if sub == "" {
		return "", errors.New("no verified subject on request")
	}
	return sub, nil
}

// GetAccessTokenFromContext returns the raw bearer token for the request.
func GetAccessTokenFromContext(c *gin.Context) (string, error) {
	token := c.GetString("accessToken")
	if token == "" {
		return "", errors.New("no access token on request")
	}
	return token, nil
}

// RequireApproved ensures the user has approved membership
func RequireApproved() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, exists := c.Get("user")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found in context"})
			c.Abort()
			return
		}

		u, ok := user.(*models.User)
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid user type"})
			c.Abort()
			return
		}

		if !u.IsApproved() {
			c.JSON(http.StatusForbidden, gin.H{"error": "Membership not approved"})
			c.Abort()
			return
		}

		c.Next()
	}
}

// RequireAdmin ensures the user has admin role
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, exists := c.Get("user")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found in context"})
			c.Abort()
			return
		}

		u, ok := user.(*models.User)
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid user type"})
			c.Abort()
			return
		}

		// Role and membership status are independent columns, so an admin role
		// alone is not enough: a pending or removed "admin" must not reach any
		// admin route, whichever group it was registered on.
		if !u.IsApproved() {
			c.JSON(http.StatusForbidden, gin.H{"error": "Membership not approved"})
			c.Abort()
			return
		}

		if !u.IsAdmin() {
			c.JSON(http.StatusForbidden, gin.H{"error": "Admin access required"})
			c.Abort()
			return
		}

		c.Next()
	}
}

// GetUserFromContext retrieves the current user from the Gin context
func GetUserFromContext(c *gin.Context) (*models.User, error) {
	user, exists := c.Get("user")
	if !exists {
		return nil, errors.New("user not found in context")
	}

	u, ok := user.(*models.User)
	if !ok {
		return nil, errors.New("invalid user type")
	}

	return u, nil
}

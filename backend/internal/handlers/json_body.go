package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// jsonBodyRule says what a handler accepts as its request body. The zero value
// is the strictest rule: a body is required and unknown fields are rejected.
type jsonBodyRule struct {
	// limit is the largest body read, in bytes.
	limit int64
	// allowEmpty accepts a request with no body and leaves the target at its
	// zero value. Only a read may set it: a write with no body has nothing to
	// say about what the caller intended.
	allowEmpty bool
	// allowUnknownFields ignores fields the target does not declare. Routes
	// whose published clients send a wider shape than the handler reads set it.
	allowUnknownFields bool
}

// decodeJSONBody reads exactly one JSON value into target.
//
// It rejects broken JSON, a value of the wrong type, a body over the limit, and
// anything after the first value. gin's ShouldBindJSON stops at the first value,
// so `{"a":1}{"b":2}` would bind the first object and drop the rest unseen.
func decodeJSONBody(c *gin.Context, target any, rule jsonBodyRule) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, rule.limit)
	decoder := json.NewDecoder(c.Request.Body)
	if !rule.allowUnknownFields {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(target); err != nil {
		// Decode reports a bare io.EOF only when there was no value at all. A
		// value cut short is io.ErrUnexpectedEOF and is never accepted.
		if rule.allowEmpty && err == io.EOF {
			return nil
		}
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

// decodeBoundedJSON is the strictest rule: one required JSON value, no unknown
// fields.
func decodeBoundedJSON(c *gin.Context, target any, limit int64) error {
	return decodeJSONBody(c, target, jsonBodyRule{limit: limit})
}

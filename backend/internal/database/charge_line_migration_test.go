package database_test

import (
	"testing"

	"github.com/weekday-masters/backend/internal/database"
)

// GORM AutoMigrate leaves a column default in place when the tag is removed,
// so an existing database would keep charge_lines.in_base DEFAULT true and any
// insert that omits it would claim the player was in the standard hours.
func TestMigrateDropsTheInBaseDefault(t *testing.T) {
	requireDB(t)
	if err := database.DB.Exec("ALTER TABLE charge_lines ALTER COLUMN in_base SET DEFAULT true").Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatal(err)
	}
	var columnDefault *string
	if err := database.DB.Raw(`SELECT column_default FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'charge_lines' AND column_name = 'in_base'`).Scan(&columnDefault).Error; err != nil {
		t.Fatal(err)
	}
	if columnDefault != nil {
		t.Fatalf("charge_lines.in_base still defaults to %s", *columnDefault)
	}
}

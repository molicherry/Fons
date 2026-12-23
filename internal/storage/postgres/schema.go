//go:build fons_data

package postgres

import (
	_ "embed"
	"fons.dev/fons/internal/storage"
)

//go:embed control.sql
var controlDDL string

//go:embed receipts.sql
var receiptDDL string

func Receipts() storage.Migration {
	return storage.Migration{Owner: "fons.receipts", ID: "0001", SQL: receiptDDL}
}
func ControlMigrations() []storage.Migration {
	return []storage.Migration{{Owner: "fons.control", ID: "0001", SQL: controlDDL}, Receipts()}
}

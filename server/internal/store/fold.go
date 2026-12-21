package store

import (
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"
)

// FoldFunction is the SQL name of Fold. SQLite's lower() folds ASCII only; list searches use this
// one so they match the way the API folds the search term and filters rows in memory.
const FoldFunction = "fp_fold"

// Fold is the case folding of list searches and name sorting.
func Fold(s string) string { return strings.ToLower(s) }

func init() {
	sqlite.MustRegisterDeterministicScalarFunction(FoldFunction, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case nil:
			return nil, nil
		case string:
			return Fold(v), nil
		case []byte:
			return Fold(string(v)), nil
		default:
			return v, nil // numbers have no case
		}
	})
}

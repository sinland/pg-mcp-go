package postgres

import (
	"errors"
	"strings"
)

// Result preserves column order, duplicate names, SQL NULL and exact numeric text.
type Result struct {
	Columns   []string    `json:"columns"`
	Rows      [][]*string `json:"rows"`
	Truncated bool        `json:"truncated"`
}

const maxResultBytes = 1 << 20

// appendRow copies PostgreSQL's transient buffers and charges at least the JSON
// size of an empty string plus a delimiter for each value.
func (r *Result) appendRow(values [][]byte, remaining *int) error {
	size := 2
	for _, v := range values {
		size += len(v) + 5
	}
	if size > *remaining {
		return errors.New("result exceeds 1 MiB budget; select fewer or smaller values")
	}
	*remaining -= size
	row := make([]*string, len(values))
	for i, v := range values {
		if v != nil {
			s := string(v)
			row[i] = &s
		}
	}
	r.Rows = append(r.Rows, row)
	return nil
}

// isQuery filters out utility and transaction commands. PostgreSQL enforces
// read-only access and single-statement parsing, including inside CTEs.
func isQuery(sql string) bool {
	if strings.ContainsRune(sql, 0) {
		return false
	}
	for {
		sql = strings.TrimLeft(sql, " \t\r\n\f\v")
		switch {
		case strings.HasPrefix(sql, "--"):
			i := strings.IndexAny(sql, "\r\n")
			if i < 0 {
				return false
			}
			sql = sql[i+1:]
		case strings.HasPrefix(sql, "/*"):
			sql = sql[2:]
			for depth := 1; depth > 0; {
				switch {
				case strings.HasPrefix(sql, "/*"):
					depth++
					sql = sql[2:]
				case strings.HasPrefix(sql, "*/"):
					depth--
					sql = sql[2:]
				case sql == "":
					return false
				default:
					sql = sql[1:]
				}
			}
		default:
			i := 0
			for i < len(sql) && (sql[i] >= 'a' && sql[i] <= 'z' || sql[i] >= 'A' && sql[i] <= 'Z') {
				i++
			}
			switch strings.ToUpper(sql[:i]) {
			case "SELECT", "WITH", "TABLE", "VALUES", "SHOW", "EXPLAIN":
				return true
			}
			return false
		}
	}
}

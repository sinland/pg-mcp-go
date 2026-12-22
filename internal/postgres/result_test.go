package postgres

import (
	"encoding/json"
	"testing"
)

func TestIsQuery(t *testing.T) {
	for _, sql := range []string{
		"select 1", "WITH t AS (SELECT 1) SELECT * FROM t",
		"  -- a\n/* outer /* nested */ */TaBlE t", "VALUES(1)",
		"SHOW transaction_read_only", "explain analyze SELECT 1",
		"SELECT ';COMMIT;'",
	} {
		if !isQuery(sql) {
			t.Errorf("rejected %q", sql)
		}
	}
	for _, sql := range []string{
		"", "--SELECT", "/* unterminated", "SELECT\x00", "COMMIT", "ROLLBACK",
		"SET transaction read write", "INSERT INTO test VALUES(1)", "DELETE FROM t",
		"COPY t TO STDOUT", "/* comment */\nDO $$ BEGIN END $$", "-- x\rUPDATE t SET i=1",
	} {
		if isQuery(sql) {
			t.Errorf("accepted %q", sql)
		}
	}
}

func TestAppendRow(t *testing.T) {
	remaining := 64
	result := Result{Columns: []string{"x", "x", "y"}}
	value := []byte("9007199254740993")
	if err := result.appendRow([][]byte{value, nil, {}}, &remaining); err != nil {
		t.Fatal(err)
	}
	value[0] = '1'
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), `{"columns":["x","x","y"],"rows":[["9007199254740993",null,""]],"truncated":false}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if err := result.appendRow([][]byte{make([]byte, 40)}, &remaining); err == nil || len(result.Rows) != 1 {
		t.Error("result budget not enforced")
	}
}

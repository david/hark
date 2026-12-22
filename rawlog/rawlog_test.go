package rawlog

import (
	"log/slog"
	"testing"

	"hark/harktest"
)

func TestLinesAreStoredInOrderWithTheirTurnOrNone(t *testing.T) {
	db := harktest.DB(t)
	w := Start(db, harktest.Clock(), slog.New(slog.DiscardHandler))
	for i := range 250 {
		turn := "t-1"
		if i%2 == 1 {
			turn = ""
		}
		w.Record("s-1", turn, "in", []byte{byte('a' + i%26)})
	}
	w.Record("s-1", "", "out", []byte("last"))
	w.Close()

	rows, err := db.Query(`select turn_id is null, direction, data from runtime_messages order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var noTurn bool
		var direction string
		var data []byte
		if err := rows.Scan(&noTurn, &direction, &data); err != nil {
			t.Fatal(err)
		}
		if n < 250 && (noTurn != (n%2 == 1) || direction != "in" || data[0] != byte('a'+n%26)) {
			t.Fatalf("row %d is %v %s %s", n, noTurn, direction, data)
		}
		if n == 250 && (string(data) != "last" || direction != "out") {
			t.Fatalf("the last row is %s %s", direction, data)
		}
		n++
	}
	if n != 251 {
		t.Errorf("got %d rows, want 251", n)
	}
}

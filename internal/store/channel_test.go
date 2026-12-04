package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestRecordChannelEvent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	id := "event-test:" + time.Now().Format(time.RFC3339Nano)
	at := time.Now().UTC().Truncate(time.Microsecond)

	if err := db.RecordChannelEvent(ctx, ChannelEvent{ChannelID: id, From: "CLOSED", To: "OPEN", Reason: "5 ошибок подряд", At: at}); err != nil {
		t.Fatal(err)
	}
	var from, to string
	var details []byte
	var got time.Time
	if err := db.Pool.QueryRow(ctx,
		`SELECT from_state, to_state, details, at FROM channel_events WHERE channel_id=$1`, id,
	).Scan(&from, &to, &details, &got); err != nil {
		t.Fatal(err)
	}
	var d map[string]string
	if err := json.Unmarshal(details, &d); err != nil {
		t.Fatal(err)
	}
	if from != "CLOSED" || to != "OPEN" || d["reason"] != "5 ошибок подряд" || !got.Equal(at) {
		t.Fatalf("got %s→%s %v at %v", from, to, d, got)
	}
}

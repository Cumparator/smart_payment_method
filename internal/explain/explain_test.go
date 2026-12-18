package explain

import (
	"encoding/json"
	"testing"
)

func TestPhraseExplainsExclusionsAndChosenChannel(t *testing.T) {
	got := Phrase("cheapest", json.RawMessage(`{
		"chosen":"ch_balanced",
		"candidates":[{"channel_id":"ch_balanced","score":56,"fee":56}],
		"excluded":[{"channel_id":"ch_slow","reason":"previous_channel_error"}]
	}`))
	want := "Канал ch_slow исключён: канал уже завершил технически неудачную попытку этого платежа. " +
		"Выбран ch_balanced по стратегии «cheapest» (оценка 56, комиссия 56 коп.)."
	if got != want {
		t.Fatalf("Phrase() = %q, want %q", got, want)
	}
}

func TestPhraseHandlesUnknownReason(t *testing.T) {
	got := Phrase("", json.RawMessage(`{"chosen":"bank-a","excluded":[{"channel_id":"bank-b","reason":"провайдер временно недоступен"}]}`))
	want := "Канал bank-b исключён: провайдер временно недоступен. Выбран bank-a."
	if got != want {
		t.Fatalf("Phrase() = %q, want %q", got, want)
	}
}

func TestPhraseRoundsToKopecks(t *testing.T) {
	got := Phrase("expected_cost", json.RawMessage(`{"chosen":"a","candidates":[{"channel_id":"a","score":739.8847385039473,"fee":153.70000000000002}]}`))
	want := "Выбран a по стратегии «expected_cost» (оценка 739.88, комиссия 153.7 коп.)."
	if got != want {
		t.Fatalf("Phrase() = %q, want %q", got, want)
	}
}

func TestPhraseHandlesMalformedDecision(t *testing.T) {
	if got := Phrase("cheapest", json.RawMessage(`{`)); got != "Не удалось сформировать объяснение выбора канала." {
		t.Fatalf("Phrase() = %q", got)
	}
}

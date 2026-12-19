package explain

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type decisionDetails struct {
	Chosen     string      `json:"chosen"`
	Candidates []candidate `json:"candidates"`
	Excluded   []excluded  `json:"excluded"`
}

type candidate struct {
	ChannelID string  `json:"channel_id"`
	Score     float64 `json:"score"`
	Fee       float64 `json:"fee"`
}

type excluded struct {
	ChannelID string `json:"channel_id"`
	Reason    string `json:"reason"`
}

// Phrase turns the router's persisted decision JSON into a concise Russian
// explanation suitable for a payment timeline or a channel decision log.
func Phrase(strategy string, raw json.RawMessage) string {
	var d decisionDetails
	if err := json.Unmarshal(raw, &d); err != nil || d.Chosen == "" {
		return "Не удалось сформировать объяснение выбора канала."
	}

	parts := make([]string, 0, len(d.Excluded)+1)
	for _, e := range d.Excluded {
		if e.ChannelID == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("Канал %s исключён: %s.", e.ChannelID, reasonText(e.Reason)))
	}

	chosen := "Выбран " + d.Chosen
	if strategy != "" {
		chosen += " по стратегии «" + strategy + "»"
	}
	for _, c := range d.Candidates {
		if c.ChannelID != d.Chosen {
			continue
		}
		chosen += fmt.Sprintf(" (оценка %s, комиссия %s коп.)", number(c.Score), number(c.Fee))
		break
	}
	parts = append(parts, chosen+".")
	return strings.Join(parts, " ")
}

func reasonText(reason string) string {
	switch reason {
	case "disabled":
		return "канал отключён в настройках"
	case "below_min_amount":
		return "сумма платежа ниже минимальной для канала"
	case "above_max_amount":
		return "сумма платежа выше максимальной для канала"
	case "outside_schedule_utc":
		return "сейчас канал не работает по расписанию UTC"
	case "previous_channel_error", "уже использовался для этого платежа":
		return "канал уже завершил технически неудачную попытку этого платежа"
	case "breaker_open":
		return "предохранитель временно отключил канал после ошибок"
	case "probe_busy":
		return "канал проходит проверку после восстановления"
	case "overloaded":
		return "канал достиг лимита одновременных запросов"
	case "":
		return "причина не указана"
	default:
		// Preserve already readable provider or domain explanations.
		return strings.ReplaceAll(reason, "_", " ")
	}
}

// number округляет до сотых (копейки) и отбрасывает лишние нули: 153.70000000000002 → 153.7.
func number(value float64) string {
	return strconv.FormatFloat(math.Round(value*100)/100, 'f', -1, 64)
}

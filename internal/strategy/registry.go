package strategy

import (
	"fmt"
	"sort"
)

// Названия стратегий в настройках и в журнале решений.
const (
	NameCheapest     = "cheapest"
	NameExpectedCost = "expected_cost"
)

// DefaultExpectedCost — стартовые параметры Стратегии 2. Денежные — в копейках.
// Подбираются на отдельном сценарии, поэтому это отправная точка, а не результат.
var DefaultExpectedCost = ExpectedCost{
	FailurePenalty: 5_000,
	SecondCost:     50,
	LoadThreshold:  0.7,
	LoadPenalty:    1_000,
}

var registry = map[string]func() Strategy{
	NameCheapest:     func() Strategy { return Cheapest{} },
	NameExpectedCost: func() Strategy { return DefaultExpectedCost },
}

// ByName возвращает стратегию с параметрами по умолчанию.
func ByName(name string) (Strategy, error) {
	mk, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("strategy: неизвестная стратегия %q (доступны: %v)", name, Names())
	}
	return mk(), nil
}

// Names — названия всех стратегий по алфавиту.
func Names() []string {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

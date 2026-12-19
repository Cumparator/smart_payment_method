// Command experiment — прогон одного сценария обеими стратегиями на виртуальных
// часах. Каналы отвечают одинаково, поэтому разница в итогах вызвана только
// выбором канала.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"text/tabwriter"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/experiment"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

func main() {
	scenarioPath := flag.String("scenario", "", "файл сценария .jsonl (cmd/scenariogen)")
	seed := flag.Int64("seed", 1, "seed прогона: от него зависят ответы каналов")
	flag.Parse()

	if *scenarioPath == "" {
		log.Fatal("укажите сценарий: -scenario scenarios/mixed-1.jsonl")
	}
	f, err := os.Open(*scenarioPath)
	if err != nil {
		log.Fatal(err)
	}
	sc, err := experiment.Read(f)
	f.Close()
	if err != nil {
		log.Fatalf("%s: %v", *scenarioPath, err)
	}

	strategies := []strategy.Strategy{
		strategy.Cheapest{},
		// Параметры ExpectedCost стартовые, не подобранные.
		strategy.DefaultExpectedCost,
	}

	fmt.Printf("Сценарий %s: %d платежей, %d каналов, %s; seed прогона: %d\n\n",
		*scenarioPath, len(sc.Payments), len(sc.Header.Channels), time.Duration(sc.Header.Duration), *seed)

	ctx := context.Background()
	results := make([]experiment.Result, len(strategies))
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Стратегия\tУспех\tКомиссия\tДлительность ср / p95\tПопыток\tСверка\tПерегрузки\tВозврат после аварии\tДвойные списания")
	broken := false
	for i, s := range strategies {
		res, err := experiment.Run(ctx, sc, s, *seed)
		if err != nil {
			log.Fatalf("%s: %v", s.Name(), err)
		}
		results[i] = res
		m := experiment.Compute(sc, res)
		fmt.Fprintf(tw, "%s\t%.2f%%\t%.3f%%\t%.2f / %.2f с\t%.3f\t%.2f%%\t%d\t%s\t%d\n",
			s.Name(), 100*m.SuccessRate, 100*m.FeeShare, m.LatencyMean, m.LatencyP95,
			m.AttemptsMean, 100*m.ReconcileShare, m.Overloads, recoveryText(m), m.DoubleCharges)
		broken = broken || m.DoubleCharges != 0 || m.ChargedNotSucceeded != 0
	}
	if err := tw.Flush(); err != nil {
		log.Fatal(err)
	}

	ag := experiment.CompareAnswers(results[0], results[1])
	fmt.Printf("\nОдинаковых вопросов к каналам (канал + ключ попытки): %d, ответили по-разному: %d\n", ag.Common, ag.Different)
	if ag.Different != 0 {
		log.Fatal("каналы отвечают по-разному: сравнение стратегий некорректно")
	}
	if broken {
		log.Fatal("нарушен учёт списаний: есть двойные списания или списания без успешного платежа")
	}
}

// recoveryText — среднее время возврата трафика на канал после аварии и число
// аварий, после которых стратегия на канал так и не вернулась.
func recoveryText(m experiment.Metrics) string {
	if m.Outages == 0 {
		return "аварий нет"
	}
	s := fmt.Sprintf("%.0f с", m.RecoveryMean)
	if m.Unrecovered > 0 {
		s = fmt.Sprintf("не вернулась (%d из %d)", m.Unrecovered, m.Outages)
		if m.Unrecovered < m.Outages {
			s = fmt.Sprintf("%.0f с, не вернулась %d из %d", m.RecoveryMean, m.Unrecovered, m.Outages)
		}
	}
	return s
}

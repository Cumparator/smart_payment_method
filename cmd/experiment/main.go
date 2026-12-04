// Command experiment compares both strategies across paired random seeds.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"text/tabwriter"

	"github.com/Cumparator/smart_payment_method/internal/experiment"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

func main() {
	scenario := flag.String("scenario", "", "сценарий JSONL")
	seed := flag.Int64("seed", 1, "первый seed сравнения")
	runs := flag.Int("runs", 30, "число парных прогонов")
	out := flag.String("out", "", "сохранить JSON-отчёт в файл; - для stdout")
	flag.Parse()
	if *scenario == "" {
		log.Fatal("укажите -scenario")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	report, err := compare(ctx, *scenario, *seed, *runs)
	if err != nil {
		log.Fatal(err)
	}
	if *out == "-" {
		if err := writeJSON(os.Stdout, report); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			log.Fatal(err)
		}
		writeErr := writeJSON(f, report)
		closeErr := f.Close()
		if writeErr != nil {
			log.Fatal(writeErr)
		}
		if closeErr != nil {
			log.Fatal(closeErr)
		}
	}

	fmt.Printf("Сценарий %s, парных прогонов %d\n", *scenario, len(report.Runs))
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "Стратегия\tПлатежи\tУспех, %\tКомиссия/успех, коп.\tp95, мс\tСверки")
	for _, m := range report.Summary {
		fmt.Fprintf(table, "%s\t%d\t%.2f\t%.2f\t%.2f\t%d\n", m.Strategy, m.Payments, 100*m.SuccessRate, m.FeePerSuccessKopecks, m.P95Milliseconds, m.ReconciliationChecks)
	}
	if err := table.Flush(); err != nil {
		log.Fatal(err)
	}
}

func compare(ctx context.Context, path string, seed int64, runs int) (experiment.Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return experiment.Report{}, err
	}
	defer f.Close()
	sc, err := experiment.Read(f)
	if err != nil {
		return experiment.Report{}, fmt.Errorf("%s: %w", path, err)
	}
	return experiment.Compare(ctx, sc, strategy.Cheapest{}, strategy.DefaultExpectedCost(), seed, runs)
}

func writeJSON(w io.Writer, report experiment.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

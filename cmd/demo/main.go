// Command demo — сценарий показа по шагам (wiki, «Сценарий демонстрации системы»):
// защита от двойного списания, авария канала и предохранитель, объяснение выбора.
// Работает с запущенным сервером (go run ./cmd/server) и сама создаёт платежи для показа.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
)

func main() {
	base := flag.String("addr", "http://localhost:8080", "адрес сервера")
	rate := flag.Float64("rate", 3, "платежей в секунду в фоновом потоке")
	victim := flag.String("channel", "", "какой канал ломать; по умолчанию — канал с наибольшим числом успешных попыток")
	auto := flag.Bool("auto", false, "не ждать Enter между шагами (для репетиции)")
	flag.Parse()

	d := &demo{base: strings.TrimRight(*base, "/"), client: &http.Client{Timeout: 10 * time.Second}, auto: *auto, in: bufio.NewReader(os.Stdin)}
	if err := d.get("/healthz", nil); err != nil {
		log.Fatalf("сервер %s не отвечает: %v (запустите go run ./cmd/server)", d.base, err)
	}

	d.step("1. Защита от двойного списания")
	d.idempotency()

	d.step("2. Фоновый поток платежей")
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { d.load(ctx, *rate) })
	time.Sleep(10 * time.Second)
	d.channels()

	d.step("3. Авария канала и предохранитель")
	d.outage(*victim)
	d.step("4. Объяснение выбора канала")
	d.explain()

	stop()
	wg.Wait()
	d.step("5. Сравнение стратегий")
	fmt.Println("Запустите эксперимент на одном сценарии для обеих стратегий:")
	fmt.Println("  go run ./cmd/scenariogen -seed 1 -payments 20000 -kind mixed")
	fmt.Println("  go run ./cmd/experiment -scenario scenarios/mixed-1.jsonl -seed 1")
}

type demo struct {
	base   string
	client *http.Client
	auto   bool
	in     *bufio.Reader

	mu      sync.Mutex
	created []string // id платежей фонового потока по порядку создания
}

type payment struct {
	ID    string
	State string
}

type channelView struct {
	ID     string  `json:"id"`
	Status string  `json:"status"`
	Load   float64 `json:"load"`
	Stats  struct {
		Attempts     int64 `json:"attempts"`
		Approved     int64 `json:"approved"`
		ChannelError int64 `json:"channel_errors"`
	} `json:"stats"`
}

func (d *demo) step(title string) {
	if !d.auto {
		fmt.Print("\n[Enter] ")
		_, _ = d.in.ReadString('\n')
	}
	fmt.Printf("\n=== %s ===\n", title)
}

// idempotency: один ключ дважды подряд и 50 раз одновременно — всегда один платёж.
func (d *demo) idempotency() {
	key := "demo-" + time.Now().Format("150405.000")
	a, errA := d.pay(key, 150_000)
	b, errB := d.pay(key, 150_000)
	if err := errors.Join(errA, errB); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Два запроса с ключом %s → платежи %s и %s (совпадают: %v)\n", key, a.ID, b.ID, a.ID == b.ID)

	key += "-x50"
	ids := make(map[string]int)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			p, err := d.pay(key, 99_900)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				ids["ошибка: "+err.Error()]++
				return
			}
			ids[p.ID]++
		})
	}
	wg.Wait()
	fmt.Printf("50 одновременных запросов с ключом %s → разных платежей: %d\n", key, len(ids))
	for id, n := range ids {
		fmt.Printf("  %s — %d ответов\n", id, n)
	}
}

// load создаёт платежи с заданной частотой, пока не отменён ctx.
func (d *demo) load(ctx context.Context, rate float64) {
	t := time.NewTicker(time.Duration(float64(time.Second) / rate))
	defer t.Stop()
	amounts := []int64{49_900, 150_000, 320_000, 1_250_000, 89_000}
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p, err := d.pay(fmt.Sprintf("demo-load-%d-%d", time.Now().UnixNano(), i), amounts[i%len(amounts)])
		if err != nil {
			continue
		}
		d.mu.Lock()
		d.created = append(d.created, p.ID)
		d.mu.Unlock()
	}
}

func (d *demo) channels() []channelView {
	var chs []channelView
	if err := d.get("/channels", &chs); err != nil {
		log.Printf("GET /channels: %v", err)
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Канал\tСостояние\tЗагрузка\tПопыток\tУспешно\tОшибок канала")
	for _, c := range chs {
		fmt.Fprintf(tw, "%s\t%s\t%.0f%%\t%d\t%d\t%d\n", c.ID, light(c.Status), 100*c.Load,
			c.Stats.Attempts, c.Stats.Approved, c.Stats.ChannelError)
	}
	_ = tw.Flush()
	return chs
}

func light(status string) string {
	switch status {
	case "CLOSED":
		return "зелёный (работает)"
	case "HALF_OPEN":
		return "жёлтый (пробные запросы)"
	case "OPEN":
		return "красный (отключён)"
	}
	return status
}

// outage ломает самый загруженный канал и ждёт, пока предохранитель его отключит,
// затем чинит и ждёт возвращения. Без эндпоинта аварии шаг пропускается.
func (d *demo) outage(victim string) {
	if victim == "" {
		chs := d.channels()
		sort.Slice(chs, func(i, j int) bool { return chs[i].Stats.Approved > chs[j].Stats.Approved })
		if len(chs) == 0 {
			return
		}
		victim = chs[0].ID
	}
	if err := d.crash(victim, true); err != nil {
		fmt.Printf("Не удалось сломать %s: %v\n", victim, err)
		fmt.Println("Эндпоинт POST /channels/{id}/crash появится после влития SCRUM-32; шаг пропущен.")
		return
	}
	fmt.Printf("Канал %s сломан. Ждём, пока предохранитель его отключит…\n", victim)
	d.waitStatus(victim, "OPEN", 60*time.Second)
	d.channels()

	if !d.auto {
		fmt.Print("\n[Enter] — починить канал ")
		_, _ = d.in.ReadString('\n')
	}
	if err := d.crash(victim, false); err != nil {
		log.Printf("починить %s: %v", victim, err)
		return
	}
	fmt.Printf("Канал %s починен. Предохранитель пускает пробные запросы и включает канал после трёх удачных…\n", victim)
	d.waitStatus(victim, "CLOSED", 3*time.Minute)
	d.channels()
}

func (d *demo) crash(id string, down bool) error {
	body, _ := json.Marshal(map[string]bool{"down": down})
	resp, err := d.client.Post(d.base+"/channels/"+id+"/crash", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (d *demo) waitStatus(id, want string, limit time.Duration) {
	deadline := time.Now().Add(limit)
	last := ""
	for time.Now().Before(deadline) {
		var chs []channelView
		if err := d.get("/channels", &chs); err == nil {
			for _, c := range chs {
				if c.ID == id && c.Status != last {
					last = c.Status
					fmt.Printf("  %s %s: %s\n", time.Now().Format("15:04:05"), id, light(c.Status))
				}
			}
			if last == want {
				return
			}
		}
		time.Sleep(time.Second)
	}
	fmt.Printf("  за %s канал %s не перешёл в %s\n", limit, id, want)
}

// explain печатает историю последнего платежа, при выборе канала для которого
// какой-то канал был исключён, — на ней видно, почему трафик ушёл с аварийного канала.
func (d *demo) explain() {
	d.mu.Lock()
	ids := append([]string(nil), d.created...)
	d.mu.Unlock()
	for i := len(ids) - 1; i >= 0; i-- {
		var tl struct {
			Payment  payment `json:"payment"`
			Timeline []struct {
				At          time.Time `json:"at"`
				Type        string    `json:"type"`
				From        string    `json:"from"`
				To          string    `json:"to"`
				Reason      string    `json:"reason"`
				Explanation string    `json:"explanation"`
			} `json:"timeline"`
		}
		if err := d.get("/payments/"+ids[i]+"/timeline", &tl); err != nil {
			continue
		}
		excluded := false
		for _, e := range tl.Timeline {
			excluded = excluded || strings.Contains(e.Explanation, "исключён")
		}
		if !excluded && i > 0 {
			continue
		}
		fmt.Printf("Платёж %s, итог %s (GET /payments/{id}/timeline):\n", tl.Payment.ID, tl.Payment.State)
		for _, e := range tl.Timeline {
			if e.Type == "decision" {
				fmt.Printf("  %s  решение: %s\n", e.At.Local().Format("15:04:05.000"), e.Explanation)
				continue
			}
			line := fmt.Sprintf("  %s  %s → %s", e.At.Local().Format("15:04:05.000"), dash(e.From), e.To)
			if e.Reason != "" {
				line += " (" + e.Reason + ")"
			}
			fmt.Println(line)
		}
		return
	}
	fmt.Println("Платежей с историей пока нет.")
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (d *demo) pay(key string, amount int64) (payment, error) {
	body, _ := json.Marshal(map[string]any{"amount": amount, "currency": "RUB"})
	req, err := http.NewRequest(http.MethodPost, d.base+"/payments", bytes.NewReader(body))
	if err != nil {
		return payment{}, err
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	var p payment
	return p, d.do(req, &p)
}

func (d *demo) get(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, d.base+path, nil)
	if err != nil {
		return err
	}
	return d.do(req, out)
}

func (d *demo) do(req *http.Request, out any) error {
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s %s: %s %s", req.Method, req.URL.Path, resp.Status, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

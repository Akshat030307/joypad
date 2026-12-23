package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/desktop"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/weekly"
)

func scan() ([]models.Model, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return models.Scan(models.Options{Dirs: cfg.ModelDirs, Supported: engine.SupportedArchs()}), nil
}

func table(write func(w *tabwriter.Writer)) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	write(w)
	return w.Flush()
}

func list(args []string) error {
	ms, err := scan()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(ms)
	}
	return table(func(w *tabwriter.Writer) {
		fmt.Fprintln(w, "KIND\tNAME\tQUANT\tPARAMS\tSIZE\tNOTE\tLOCATION")
		for _, m := range ms {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Kind, m.Name, m.Quant, models.Count(m.Params), models.Bytes(m.Size), m.Note, m.Source)
		}
	})
}

// flags splits args into the known flags that are set and everything else.
func flags(args []string, known ...string) (set map[string]bool, rest []string, err error) {
	set = map[string]bool{}
next:
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			for _, k := range known {
				if a == k {
					set[k] = true
					continue next
				}
			}
			return nil, nil, fmt.Errorf("unknown option %s", a)
		}
		rest = append(rest, a)
	}
	return set, rest, nil
}

// ---- rm ----

func rm(args []string) error {
	set, words, err := flags(args, "--yes", "--trash")
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New("which model? For example: joypad rm qwen3-4b q4_k_m")
	}
	ms, err := scan()
	if err != nil {
		return err
	}
	found := models.Find(ms, strings.Join(words, " "))
	switch {
	case len(found) == 0:
		return fmt.Errorf("no model matches %q; see joypad list", strings.Join(words, " "))
	case len(found) > 1:
		fmt.Println("Several models match. Add the quant, or use the full path:")
		_ = table(func(w *tabwriter.Writer) {
			for _, m := range found {
				fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", m.Name, m.Quant, models.Bytes(m.Size), m.Path)
			}
		})
		return errors.New("nothing was deleted")
	}
	r, err := models.PlanRemoval(found[0])
	if err != nil {
		return err
	}
	fmt.Printf("%s %s\n", r.Model.Name, r.Model.Quant)
	for i, f := range r.Files {
		if i == 12 {
			fmt.Printf("  and %d more files\n", len(r.Files)-i)
			break
		}
		fmt.Println("  " + f)
	}
	if by := r.UsedBy(); by != "" {
		fmt.Println("In use right now by " + by + ".")
	}
	verb, done := "Permanently delete this and free "+models.Bytes(r.Size)+"?", "Deleted, "+models.Bytes(r.Size)+" freed."
	if set["--trash"] {
		verb, done = "Move this to the trash ("+models.Bytes(r.Size)+")?", "Moved to the trash. The space is freed when you empty it."
	}
	if !set["--yes"] {
		fmt.Print(verb + " [y/N] ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Nothing was deleted.")
			return nil
		}
	}
	if err := r.Run(set["--trash"]); err != nil {
		return err
	}
	fmt.Println(done)
	return nil
}

// ---- weekly ----

func weeklyCmd(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	set, words, err := flags(args, "--refresh", "--notify")
	if err != nil {
		return err
	}
	if len(words) > 0 && words[0] == "get" {
		return get(ctx, words[1:])
	}
	if len(words) > 0 {
		return fmt.Errorf("unknown weekly command %q; try: joypad weekly get 1", words[0])
	}
	l := weekly.Load()
	if set["--refresh"] || set["--notify"] || len(l.Picks) == 0 {
		tty := isTerminal()
		l, err = weekly.Refresh(ctx, func(s string) {
			if tty {
				fmt.Fprint(os.Stderr, "\r\x1b[K"+s)
			}
		})
		if tty {
			fmt.Fprint(os.Stderr, "\r\x1b[K")
		}
		if err != nil {
			return err
		}
	}
	if set["--notify"] {
		var names []string
		for _, p := range l.Picks[:min(3, len(l.Picks))] {
			names = append(names, p.Name)
		}
		body := strings.Join(names, ", ")
		if n := len(l.Picks) - len(names); n > 0 {
			body += fmt.Sprintf(" and %d more", n)
		}
		if err := desktop.Notify("Models to test this week", body+"\nOpen joypad, or run: joypad weekly"); err != nil {
			fmt.Fprintf(os.Stderr, "could not show a notification: %v\n", err) // the list is saved, so this is not a failure
		}
	}
	fmt.Printf("Models to test, from %s\n\n", l.Fetched.Format("Monday 2 January"))
	_ = table(func(w *tabwriter.Writer) {
		fmt.Fprintln(w, "#\tMODEL\tQUANT\tPARAMS\tSIZE\tRUNS ON\tRELEASED\tFROM\t")
		for i, p := range l.Picks {
			note := p.Note
			if p.Have() {
				note = "downloaded"
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", i+1, p.Name, p.Quant, models.Count(p.Params), models.Bytes(p.Size), p.Fit, p.Age(), p.Repo, note)
		}
	})
	fmt.Println("\nDownload with: joypad weekly get 1")
	return nil
}

func isTerminal() bool {
	st, err := os.Stderr.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func get(ctx context.Context, words []string) error {
	l := weekly.Load()
	if len(l.Picks) == 0 {
		return errors.New("there is no list yet; run joypad weekly first")
	}
	var picks []weekly.Pick
	for _, w := range words {
		n, err := strconv.Atoi(strings.TrimPrefix(w, "#"))
		if err != nil || n < 1 || n > len(l.Picks) {
			return fmt.Errorf("%q is not a number from the list (1 to %d)", w, len(l.Picks))
		}
		picks = append(picks, l.Picks[n-1])
	}
	if len(picks) == 0 {
		return errors.New("which one? For example: joypad weekly get 1")
	}
	m := &jobs.Manager{}
	defer m.Shutdown()
	for _, p := range picks {
		if p.Have() {
			fmt.Printf("%s is already downloaded\n", p.Name)
			continue
		}
		fmt.Printf("%s %s, %s\n", p.Name, p.Quant, models.Bytes(p.Size))
		j := m.Start(p.Title(), p.Download)
		for {
			v := j.View()
			if v.Status != jobs.Running {
				if isTerminal() {
					fmt.Fprint(os.Stderr, "\r\x1b[K")
				}
				if v.Status == jobs.Cancelled {
					return errors.New("cancelled; run the same command again to resume")
				} else if v.Err != "" {
					return errors.New(v.Err)
				}
				fmt.Println(v.Result)
				break
			}
			if isTerminal() {
				fmt.Fprint(os.Stderr, "\r\x1b[K"+ansi.Truncate(fmt.Sprintf("%3.0f%%  %s", max(0, v.Progress)*100, v.Step), 78, "…"))
			}
			select {
			case <-ctx.Done():
				m.Shutdown()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	return nil
}

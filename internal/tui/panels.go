package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

func short(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func (a *App) jobsKey(k tea.KeyMsg) tea.Cmd {
	views := a.jobs.Views()
	switch k.String() {
	case "esc":
		a.show(screenChat)
	case "up":
		a.jobCur = max(0, a.jobCur-1)
	case "down":
		a.jobCur = min(max(0, len(views)-1), a.jobCur+1)
	case "x":
		if a.jobCur < len(views) && views[a.jobCur].Status == jobs.Running {
			a.jobs.Cancel(views[a.jobCur].ID)
		}
	case "/":
		return a.open(a.palette())
	}
	return nil
}

func (a *App) jobsView(w, h int) string {
	views := a.jobs.Views()
	out := []string{sBold.Render("Jobs"), sMuted.Render("Conversions, downloads and benchmarks keep running while you use other screens."), ""}
	if len(views) == 0 {
		out = append(out, sFaint.Render("Nothing has run yet. Try /quantize, /download or /bench."))
	}
	a.jobCur = min(a.jobCur, max(0, len(views)-1))
	listH := max(1, h/6)
	from := max(0, a.jobCur-listH+1)
	for i := from; i < len(views) && i < from+listH; i++ {
		v := views[i]
		cur := "  "
		if i == a.jobCur {
			cur = sAccent.Render("┃ ")
		}
		var icon, state string
		switch v.Status {
		case jobs.Running:
			icon = a.spin()
			pct := ""
			if v.Progress >= 0 {
				pct = bar(v.Progress, 24) + sText.Render(fmt.Sprintf(" %3.0f%%  ", v.Progress*100))
			}
			state = pct + sMuted.Render(v.Step)
		case jobs.Done:
			icon, state = sGreen.Render("✓"), sMuted.Render(v.Result)
		case jobs.Failed:
			icon, state = sRed.Render("✗"), sRed.Render(strings.SplitN(v.Err, "\n", 2)[0])
		case jobs.Cancelled:
			icon, state = sYellow.Render("–"), sMuted.Render("cancelled")
		}
		out = append(out, cur+icon+" "+spread(sText.Render(v.Title), sMuted.Render(short(v.Elapsed())), w-4), cur+"  "+fit(state, w-4), "")
	}
	if a.jobCur < len(views) {
		v := views[a.jobCur]
		log := v.Log
		if v.Err != "" {
			log = append(log, strings.Split(wrap(v.Err, w), "\n")...)
		}
		room := h - len(out) - 3
		if room > 0 && len(log) > 0 {
			out = append(out, sFaint.Render("─ log "+strings.Repeat("─", max(0, w-6))))
			for _, l := range log[max(0, len(log)-room):] {
				out = append(out, sMuted.Render(fit(strings.ReplaceAll(l, "\t", "  "), w)))
			}
		}
	}
	return block(strings.Join(out, "\n"), w, h-1) + "\n" + sFaint.Render("↑↓ select  x cancel  esc back")
}

func (a *App) benchKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		a.show(screenChat)
	case "n", "enter":
		return a.open(a.benchPicker())
	case "up":
		a.benchOff = max(0, a.benchOff-1)
	case "down":
		a.benchOff++
	case "/":
		return a.open(a.palette())
	}
	return nil
}

func (a *App) benchView(w, h int) string {
	rs := engine.LoadResults()
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].BaseLabel != rs[j].BaseLabel {
			return rs[i].BaseLabel < rs[j].BaseLabel
		}
		if rs[i].Size != rs[j].Size {
			return rs[i].Size > rs[j].Size
		}
		return rs[i].GenTPS > rs[j].GenTPS
	})
	out := []string{sBold.Render("Benchmarks"), sMuted.Render("512-token prompt, 128-token reply, 3 runs. Perplexity on WikiText-2: lower is better."), ""}
	if len(rs) == 0 {
		out = append(out, sFaint.Render("No results yet. Press n to benchmark a model."))
	} else {
		name := max(14, w-92)
		row := func(c ...string) string {
			ws := []int{9, 8, 8, 12, 10, 8, 6, 8, 14}
			s := fit(c[0], name)
			for i, x := range c[1:] {
				s += " " + right(x, ws[i])
			}
			return s
		}
		out = append(out, sMuted.Render(row("Model", "Quant", "Size", "Ran on", "Reply tok/s", "Read tok/s", "1st tok", "Load", "VRAM", "Perplexity")))
		// The largest measured file of a model is the reference for quality loss.
		ref := map[string]engine.Result{}
		for _, r := range rs {
			if _, ok := ref[r.BaseLabel]; !ok && r.Perplexity > 0 {
				ref[r.BaseLabel] = r
			}
		}
		a.benchOff = min(a.benchOff, max(0, len(rs)-1))
		last := ""
		for i, r := range rs[a.benchOff:] {
			if i > 0 && r.BaseLabel != last {
				out = append(out, "")
			}
			last = r.BaseLabel
			ppl := sFaint.Render("not measured")
			if r.Perplexity > 0 {
				ppl = sText.Render(fmt.Sprintf("%.2f", r.Perplexity))
				if b := ref[r.BaseLabel]; b.Path != r.Path {
					d := (r.Perplexity/b.Perplexity - 1) * 100
					st := sGreen
					if d > 5 {
						st = sRed
					} else if d > 1.5 {
						st = sYellow
					}
					ppl += " " + st.Render(fmt.Sprintf("%+.1f%%", d))
				}
			}
			vram := models.Bytes(r.VRAM)
			if r.VRAM == 0 {
				vram = "none"
			}
			out = append(out, row(sText.Render(r.Name), sAccent.Render(r.Quant), models.Bytes(r.Size), r.Place(),
				sGreen.Render(fmt.Sprintf("%.1f", r.GenTPS))+sFaint.Render(fmt.Sprintf(" ±%.1f", r.GenStdDev)),
				fmt.Sprintf("%.0f", r.PromptTPS), fmt.Sprintf("%.0fms", r.TTFT.Seconds()*1000), fmt.Sprintf("%.1fs", r.LoadTime.Seconds()), vram, ppl))
		}
	}
	return block(strings.Join(out, "\n"), w, h-1) + "\n" + sFaint.Render("n new benchmark  ↑↓ scroll  esc back")
}

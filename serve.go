package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Akshat030307/joypad/internal/api"
	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

// ---- serve ----

func serve(args []string) error {
	_, words, err := flags(args)
	if err != nil {
		return err
	}
	if err := checkOnly(); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ms, err := scan()
	if err != nil {
		return err
	}
	st := api.State{Models: ms, Current: cfg.LastModel, Context: cfg.Context, Device: cfg.Device}
	if len(words) > 0 {
		var found []models.Model
		for _, m := range models.Find(ms, strings.Join(words, " ")) {
			if m.Runnable() {
				found = append(found, m)
			}
		}
		if len(found) != 1 {
			return fmt.Errorf("%d models match %q; see joypad list", len(found), strings.Join(words, " "))
		}
		st.Current = found[0].Path
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	eng := engine.New()
	defer eng.Unload()
	s, err := api.Start(eng, cfg.Port, st, func(l string) { fmt.Println(l) })
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Printf("Serving your models at %s, for this computer only.\nModels load when a program asks for them. To connect one, run: joypad api\nctrl+c to stop.\n\n", api.URL(cfg.Port))
	<-ctx.Done()
	return nil
}

// ---- api ----

type apiModel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Context int    `json:"context"`
}

func apiInfo(args []string) error {
	set, _, err := flags(args, "--json")
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	key, err := api.Key()
	if err != nil {
		return err
	}
	url := api.URL(cfg.Port)
	if set["--json"] {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"url": url, "key": key, "running": answering(url, key)})
	}
	ms, err := scan()
	if err != nil {
		return err
	}
	var list []apiModel
	for _, e := range api.Entries(ms) {
		c := cfg.Context
		if e.Model.CtxTrain > 0 {
			c = min(c, int(e.Model.CtxTrain))
		}
		list = append(list, apiModel{e.ID, strings.TrimSpace(e.Model.Name + " " + e.Model.Quant), c})
	}
	state := "off. Turn it on with /api in the app, or run: joypad serve"
	if answering(url, key) {
		state = "on"
	}
	fmt.Printf("Local API   %s\nAddress     %s\nKey         %s\n\nModels\n", state, url, key)
	fmt.Printf("  %-32s the one chosen in the app\n", api.Current)
	for _, m := range list {
		fmt.Println("  " + m.ID)
	}
	fmt.Printf("\nOpenCode: merge this into ~/.config/opencode/opencode.json\n\n%s\n", openCode(url, key, list))
	if cfg.Context < 16384 {
		fmt.Printf("\nOpenCode's own instructions take about 9000 tokens, and your context is %d.\nSet Context to 16384 or more in /settings first, or its requests will fail.\n", cfg.Context)
	}
	fmt.Printf("\nPrograms that use the OpenAI settings:\n\n  export OPENAI_BASE_URL=%s OPENAI_API_KEY=%s\n", url, key)
	return nil
}

// openCode returns a provider entry for OpenCode's settings file.
func openCode(url, key string, list []apiModel) string {
	ms := map[string]any{}
	for _, m := range list {
		// OpenCode sets the output aside, so a large one leaves it no room to work in.
		ms[m.ID] = map[string]any{"name": m.Name, "limit": map[string]int{"context": m.Context, "output": min(8192, m.Context/4)}}
	}
	b, _ := json.MarshalIndent(map[string]any{"provider": map[string]any{"joypad": map[string]any{
		"npm": "@ai-sdk/openai-compatible", "name": "Joypad (local)",
		"options": map[string]string{"baseURL": url, "apiKey": key}, "models": ms}}}, "", "  ")
	return string(b)
}

func answering(url, key string) bool {
	req, err := http.NewRequest("GET", url+"/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

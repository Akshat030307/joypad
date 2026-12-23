// Package config holds user settings and the app's on-disk locations.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

// Device says where models run.
type Device string

const (
	Auto Device = "auto" // as much on the GPU as fits, the rest on the CPU
	GPU  Device = "gpu"  // all of it on the GPU, or not at all
	CPU  Device = "cpu"  // leave the GPU alone
)

// Config is stored as JSON in ~/.config/joypad/config.json.
type Config struct {
	ModelDirs   []string `json:"model_dirs"` // extra places to search
	LastModel   string   `json:"last_model"`
	System      string   `json:"system_prompt"`
	Context     int      `json:"context"`
	MaxTokens   int      `json:"max_tokens"`
	Temperature float64  `json:"temperature"`
	TopP        float64  `json:"top_p"`
	TopK        int      `json:"top_k"`
	Thinking    string   `json:"thinking"`   // auto, on, off
	Home        string   `json:"home"`       // landing page: shelf, still, simple
	Tools       bool     `json:"tools"`      // let models use tools in the working folder
	Web         bool     `json:"web"`        // let models search the web
	SearchURL   string   `json:"search_url"` // a SearXNG server, instead of DuckDuckGo
	Device      Device   `json:"device"`     // auto, gpu, cpu
	SaveChats   bool     `json:"save_chats"`
	API         bool     `json:"api"` // let other programs on this computer use the models
	Port        int      `json:"api_port"`
}

func Default() Config {
	return Config{Context: 8192, MaxTokens: 2048, Temperature: 0.7, TopP: 0.95, TopK: 40, Thinking: "auto", Home: "shelf", Device: Auto, SaveChats: true, Port: 4747}
}

// base honours the XDG variables everywhere. Otherwise Linux and macOS use the XDG folders
// under the home folder, and Windows its own application folders.
func base(env, fallback, windows string) string {
	if d := os.Getenv(env); filepath.IsAbs(d) {
		return filepath.Join(d, "joypad")
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv(windows); filepath.IsAbs(d) {
			if env == "XDG_CACHE_HOME" {
				return filepath.Join(d, "joypad", "cache")
			}
			return filepath.Join(d, "joypad")
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, "joypad")
}

func ConfigDir() string { return base("XDG_CONFIG_HOME", ".config", "APPDATA") }
func DataDir() string   { return base("XDG_DATA_HOME", ".local/share", "LOCALAPPDATA") }
func CacheDir() string  { return base("XDG_CACHE_HOME", ".cache", "LOCALAPPDATA") }
func ModelsDir() string { return filepath.Join(DataDir(), "models") }

func path() string { return filepath.Join(ConfigDir(), "config.json") }

// Load reads the config, keeping defaults for anything missing.
func Load() (Config, error) {
	c := Default()
	b, err := os.ReadFile(path())
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Default(), err
	}
	if c.Home != "still" && c.Home != "simple" {
		c.Home = "shelf" // also replaces names of earlier landing pages
	}
	if c.Device != GPU && c.Device != CPU {
		c.Device = Auto
	}
	return c, nil
}

func (c Config) Save() error { return WriteJSON(path(), c) }

// WriteJSON writes v atomically, creating parent directories.
func WriteJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(p, b)
}

// WriteFileAtomic replaces p with b, so readers see the old or the new file, never half of one.
func WriteFileAtomic(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

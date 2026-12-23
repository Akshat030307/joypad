// Package history keeps past chats on disk, one file each.
package history

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/agent"
	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
)

// Info describes a chat. It is the first line of the file, so listing chats
// does not read all of them.
type Info struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Model   string    `json:"model"` // path of the last model used
	Name    string    `json:"name"`  // and its name
	Dir     string    `json:"dir"`   // working folder
	Turns   int       `json:"turns"` // messages from the user
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Turn is one message or tool call.
type Turn struct {
	User     bool          `json:"user,omitempty"`
	Text     string        `json:"text,omitempty"`
	Thinking string        `json:"thinking,omitempty"`
	Model    string        `json:"model,omitempty"`
	Stats    *engine.Stats `json:"stats,omitempty"`
	Stopped  bool          `json:"stopped,omitempty"`
	Tool     *Step         `json:"tool,omitempty"`
}

// Step is a tool call with its outcome.
type Step struct {
	ID      string       `json:"id"`
	Title   string       `json:"title"`
	Command string       `json:"command,omitempty"`
	Diff    []agent.Line `json:"diff,omitempty"`
	State   string       `json:"state"`
	Result  string       `json:"result,omitempty"`
}

func dir() string { return filepath.Join(config.DataDir(), "chats") }

func file(id string) (string, error) {
	if id == "" || id != filepath.Base(id) || strings.HasPrefix(id, ".") {
		return "", fmt.Errorf("%q is not a chat", id)
	}
	return filepath.Join(dir(), id+".json"), nil
}

// NewID returns a name that sorts by time.
func NewID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b)
}

// Title makes a title from the first message.
func Title(text string) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > 80 {
		r = append(r[:79:79], '…')
	}
	return string(r)
}

// Save writes a chat. Only the user can read the file, as chats are private.
func Save(in Info, turns []Turn) error {
	p, err := file(in.ID)
	if err != nil {
		return err
	}
	head, err := json.Marshal(in)
	if err != nil {
		return err
	}
	body, err := json.Marshal(turns)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, slices.Concat(head, []byte("\n"), body, []byte("\n")), 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// Load reads a whole chat.
func Load(id string) (Info, []Turn, error) {
	p, err := file(id)
	if err != nil {
		return Info{}, nil, err
	}
	f, err := os.ReadFile(p)
	if err != nil {
		return Info{}, nil, err
	}
	head, body, _ := strings.Cut(string(f), "\n")
	var in Info
	var turns []Turn
	err = errors.Join(json.Unmarshal([]byte(head), &in), json.Unmarshal([]byte(body), &turns))
	return in, turns, err
}

// List returns every chat, newest first. Files it cannot read are left out.
func List() []Info {
	ps, _ := filepath.Glob(filepath.Join(dir(), "*.json"))
	var out []Info
	for _, p := range ps {
		if in, err := info(p); err == nil && in.ID+".json" == filepath.Base(p) {
			out = append(out, in)
		}
	}
	slices.SortFunc(out, func(a, b Info) int { return b.Updated.Compare(a.Updated) })
	return out
}

func info(p string) (in Info, err error) {
	f, err := os.Open(p)
	if err != nil {
		return in, err
	}
	defer f.Close()
	head, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return in, err
	}
	return in, json.Unmarshal(head, &in)
}

// Delete removes a chat for good.
func Delete(id string) error {
	p, err := file(id)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

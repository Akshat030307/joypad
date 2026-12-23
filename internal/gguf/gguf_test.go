package gguf

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

type w struct{ bytes.Buffer }

func (b *w) n(v any)      { _ = binary.Write(b, binary.LittleEndian, v) }
func (b *w) str(s string) { b.n(uint64(len(s))); b.WriteString(s) }

func sample() []byte {
	b := &w{}
	b.WriteString("GGUF")
	b.n(uint32(3))
	b.n(uint64(2)) // tensors
	b.n(uint64(5)) // keys
	b.str("general.architecture")
	b.n(uint32(8))
	b.str("llama")
	b.str("llama.context_length")
	b.n(uint32(4))
	b.n(uint32(4096))
	b.str("general.file_type")
	b.n(uint32(4))
	b.n(uint32(15))
	b.str("tokenizer.ggml.tokens")
	b.n(uint32(9))
	b.n(uint32(8))
	b.n(uint64(2))
	b.str("a")
	b.str("hello")
	b.str("scores")
	b.n(uint32(9))
	b.n(uint32(6))
	b.n(uint64(3))
	b.n([3]float32{})
	for _, dims := range [][]uint64{{10, 20}, {7}} {
		b.str("t")
		b.n(uint32(len(dims)))
		b.n(dims)
		b.n(uint32(0))
		b.n(uint64(0))
	}
	return b.Bytes()
}

func write(t *testing.T, b []byte) string {
	p := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRead(t *testing.T) {
	g, err := Read(write(t, sample()))
	if err != nil {
		t.Fatal(err)
	}
	if g.Arch() != "llama" || g.ArchInt("context_length") != 4096 || g.Quant() != "Q4_K_M" || g.Params != 207 {
		t.Errorf("got arch=%q ctx=%d quant=%q params=%d", g.Arch(), g.ArchInt("context_length"), g.Quant(), g.Params)
	}
	if a, _ := g.KV["tokenizer.ggml.tokens"].(Array); a.Len != 2 {
		t.Errorf("token array length = %d", a.Len)
	}
}

// Every truncation must fail cleanly rather than panic or hang.
func TestTruncated(t *testing.T) {
	full := sample()
	for n := range full {
		if _, err := Read(write(t, full[:n])); err == nil {
			t.Fatalf("no error for a file cut to %d of %d bytes", n, len(full))
		}
	}
}

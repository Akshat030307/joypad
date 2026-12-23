// Package gguf reads the metadata header of GGUF model files.
// It never touches tensor data, so inspecting a 10 GB file takes milliseconds.
package gguf

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

const magic = "GGUF"

// Array stands in for array values: only the length is kept, since the arrays
// in practice are vocabularies with hundreds of thousands of entries.
type Array struct{ Len uint64 }

// File is the parsed header of a GGUF file.
type File struct {
	Version uint32
	KV      map[string]any
	Tensors uint64
	Params  uint64 // total number of weights across all tensors
}

var ErrNotGGUF = errors.New("not a GGUF file")

type reader struct {
	r   *bufio.Reader
	err error
	buf [8]byte
}

func (r *reader) bytes(n int) []byte {
	if r.err != nil {
		return r.buf[:n]
	}
	_, r.err = io.ReadFull(r.r, r.buf[:n])
	return r.buf[:n]
}
func (r *reader) u32() uint32 { return binary.LittleEndian.Uint32(r.bytes(4)) }
func (r *reader) u64() uint64 { return binary.LittleEndian.Uint64(r.bytes(8)) }

func (r *reader) skip(n uint64) {
	for n > 0 && r.err == nil {
		step := min(n, 1<<30)
		_, r.err = r.r.Discard(int(step))
		n -= step
	}
}

func (r *reader) str() string {
	n := r.u64()
	if r.err != nil {
		return ""
	}
	if n > 64<<20 {
		r.err = fmt.Errorf("corrupt header: string of %d bytes", n)
		return ""
	}
	b := make([]byte, n)
	_, r.err = io.ReadFull(r.r, b)
	return string(b)
}

// width returns the byte size of fixed-size value types, or 0.
func width(t uint32) uint64 {
	switch t {
	case 0, 1, 7:
		return 1
	case 2, 3:
		return 2
	case 4, 5, 6:
		return 4
	case 10, 11, 12:
		return 8
	}
	return 0
}

func (r *reader) value(t uint32) any {
	switch t {
	case 0:
		return uint64(r.bytes(1)[0])
	case 1:
		return int64(int8(r.bytes(1)[0]))
	case 2:
		return uint64(binary.LittleEndian.Uint16(r.bytes(2)))
	case 3:
		return int64(int16(binary.LittleEndian.Uint16(r.bytes(2))))
	case 4:
		return uint64(r.u32())
	case 5:
		return int64(int32(r.u32()))
	case 6:
		return float64(math.Float32frombits(r.u32()))
	case 7:
		return r.bytes(1)[0] != 0
	case 8:
		return r.str()
	case 9:
		et, n := r.u32(), r.u64()
		if w := width(et); w > 0 {
			if n > 1<<32 {
				r.err = fmt.Errorf("corrupt header: array of %d elements", n)
				return nil
			}
			r.skip(n * w)
		} else if et == 8 {
			for i := uint64(0); i < n && r.err == nil; i++ {
				r.skip(r.u64())
			}
		} else if r.err == nil {
			r.err = fmt.Errorf("unsupported array element type %d", et)
		}
		return Array{Len: n}
	case 10:
		return r.u64()
	case 11:
		return int64(r.u64())
	case 12:
		return math.Float64frombits(r.u64())
	}
	if r.err == nil {
		r.err = fmt.Errorf("unknown value type %d", t)
	}
	return nil
}

// Read parses the header of the file at path.
func Read(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &reader{r: bufio.NewReaderSize(f, 1<<20)}

	if string(r.bytes(4)) != magic || r.err != nil {
		return nil, ErrNotGGUF
	}
	g := &File{KV: map[string]any{}}
	g.Version = r.u32()
	if r.err == nil && (g.Version < 2 || g.Version > 3) {
		return nil, fmt.Errorf("unsupported GGUF version %d", g.Version)
	}
	g.Tensors = r.u64()
	nkv := r.u64()
	for i := uint64(0); i < nkv && r.err == nil; i++ {
		key := r.str()
		val := r.value(r.u32())
		if r.err == nil {
			g.KV[key] = val
		}
	}
	for i := uint64(0); i < g.Tensors && r.err == nil; i++ {
		r.skip(r.u64()) // name
		dims := r.u32()
		if dims > 8 {
			r.err = fmt.Errorf("corrupt header: tensor with %d dimensions", dims)
			break
		}
		n := uint64(1)
		for d := uint32(0); d < dims; d++ {
			n *= r.u64()
		}
		r.skip(4 + 8) // type, offset
		if r.err == nil {
			g.Params += n
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, r.err)
	}
	return g, nil
}

// String returns a string value, or "" when absent.
func (g *File) String(key string) string { s, _ := g.KV[key].(string); return s }

// Int returns an integer value, or 0 when absent or not an integer.
func (g *File) Int(key string) int64 {
	switch v := g.KV[key].(type) {
	case uint64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

// Has reports whether key exists.
func (g *File) Has(key string) bool { _, ok := g.KV[key]; return ok }

// Arch is general.architecture.
func (g *File) Arch() string { return g.String("general.architecture") }

// ArchInt reads an architecture-prefixed integer such as llama.context_length.
func (g *File) ArchInt(suffix string) int64 { return g.Int(g.Arch() + "." + suffix) }

var fileTypes = map[int64]string{
	0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1", 7: "Q8_0", 8: "Q5_0", 9: "Q5_1",
	10: "Q2_K", 11: "Q3_K_S", 12: "Q3_K_M", 13: "Q3_K_L", 14: "Q4_K_S", 15: "Q4_K_M",
	16: "Q5_K_S", 17: "Q5_K_M", 18: "Q6_K", 19: "IQ2_XXS", 20: "IQ2_XS", 21: "Q2_K_S",
	22: "IQ3_XS", 23: "IQ3_XXS", 24: "IQ1_S", 25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M",
	28: "IQ2_S", 29: "IQ2_M", 30: "IQ4_XS", 31: "IQ1_M", 32: "BF16", 36: "TQ1_0",
	37: "TQ2_0", 38: "MXFP4_MOE",
}

// Quant names the quantization recorded in general.file_type, or "".
func (g *File) Quant() string {
	if !g.Has("general.file_type") {
		return ""
	}
	return fileTypes[g.Int("general.file_type")]
}

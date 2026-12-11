package vocals

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// This file reads an ONNX model (a protocol buffer) as far as running it here needs: its graph's
// nodes in order, their attributes, and the weights (float32 tensors, raw or listed).

// Tensor is a dense float32 array in row-major order.
type Tensor struct {
	Shape []int
	Data  []float32
}

func size(shape []int) int {
	n := 1
	for _, d := range shape {
		n *= d
	}
	return n
}

// attr is one attribute of a node: a whole number, a list of them, or a float.
type attr struct {
	i    int64
	ints []int64
	f    float32
}

type node struct {
	op      string
	in, out []string
	attrs   map[string]attr
}

func (n *node) int(name string, def int64) int64 {
	if a, ok := n.attrs[name]; ok {
		return a.i
	}
	return def
}

func (n *node) ints(name string) []int64 { return n.attrs[name].ints }

func (n *node) float(name string, def float32) float32 {
	if a, ok := n.attrs[name]; ok {
		return a.f
	}
	return def
}

// Model is an ONNX graph ready to run.
type Model struct {
	nodes   []node
	consts  map[string]*Tensor
	inputs  []string
	outputs []string
}

// wire reads protocol buffer fields one after another.
type wire struct {
	b   []byte
	err error
}

func (w *wire) varint() uint64 {
	v, n := binary.Uvarint(w.b)
	if n <= 0 {
		w.fail("bad varint")
		return 0
	}
	w.b = w.b[n:]
	return v
}

func (w *wire) fail(msg string) {
	if w.err == nil {
		w.err = errors.New("onnx: " + msg)
	}
	w.b = nil
}

// next gives the next field's number and wire type; ok is false at the end or on an error.
func (w *wire) next() (field int, typ int, ok bool) {
	if len(w.b) == 0 || w.err != nil {
		return 0, 0, false
	}
	k := w.varint()
	return int(k >> 3), int(k & 7), w.err == nil
}

func (w *wire) bytes() []byte {
	n := w.varint()
	if w.err != nil || n > uint64(len(w.b)) {
		w.fail("field past the end")
		return nil
	}
	b := w.b[:n]
	w.b = w.b[n:]
	return b
}

func (w *wire) fixed32() uint32 {
	if len(w.b) < 4 {
		w.fail("field past the end")
		return 0
	}
	v := binary.LittleEndian.Uint32(w.b)
	w.b = w.b[4:]
	return v
}

func (w *wire) skip(typ int) {
	switch typ {
	case 0:
		w.varint()
	case 1:
		if len(w.b) < 8 {
			w.fail("field past the end")
			return
		}
		w.b = w.b[8:]
	case 2:
		w.bytes()
	case 5:
		w.fixed32()
	default:
		w.fail(fmt.Sprintf("wire type %d", typ))
	}
}

// varints reads a repeated whole number field, packed or not.
func (w *wire) varints(typ int, to []int64) []int64 {
	if typ == 0 {
		return append(to, int64(w.varint()))
	}
	p := wire{b: w.bytes()}
	for len(p.b) > 0 && p.err == nil {
		to = append(to, int64(p.varint()))
	}
	if p.err != nil {
		w.fail(p.err.Error())
	}
	return to
}

// ParseModel reads an ONNX model.
func ParseModel(b []byte) (*Model, error) {
	w := wire{b: b}
	var graph []byte
	for {
		f, t, ok := w.next()
		if !ok {
			break
		}
		if f == 7 && t == 2 {
			graph = w.bytes()
		} else {
			w.skip(t)
		}
	}
	if w.err != nil {
		return nil, w.err
	}
	if graph == nil {
		return nil, errors.New("onnx: no graph")
	}
	m := &Model{consts: map[string]*Tensor{}}
	g := wire{b: graph}
	for {
		f, t, ok := g.next()
		if !ok {
			break
		}
		switch {
		case f == 1 && t == 2:
			n, err := parseNode(g.bytes())
			if err != nil {
				return nil, err
			}
			m.nodes = append(m.nodes, n)
		case f == 5 && t == 2:
			name, ten, err := parseTensor(g.bytes())
			if err != nil {
				return nil, err
			}
			m.consts[name] = ten
		case (f == 11 || f == 12) && t == 2:
			name := valueName(g.bytes())
			if f == 11 {
				m.inputs = append(m.inputs, name)
			} else {
				m.outputs = append(m.outputs, name)
			}
		default:
			g.skip(t)
		}
	}
	if g.err != nil {
		return nil, g.err
	}
	m.fuse()
	return m, nil
}

// fuse makes each Sigmoid whose output only the Mul of its input by it reads one Swish (x·sigmoid(x),
// as an EfficientNet has after most of its convolutions): one pass over the values instead of two.
func (m *Model) fuse() {
	readers := map[string][]int{}
	for i, n := range m.nodes {
		for _, in := range n.in {
			readers[in] = append(readers[in], i)
		}
	}
	for _, o := range m.outputs {
		readers[o] = append(readers[o], -1)
	}
	gone := make([]bool, len(m.nodes))
	for i, n := range m.nodes {
		if n.op != "Sigmoid" || len(n.in) != 1 || len(n.out) != 1 || len(readers[n.out[0]]) != 1 {
			continue
		}
		j := readers[n.out[0]][0]
		if j < 0 {
			continue
		}
		mul := &m.nodes[j]
		x, y := n.in[0], n.out[0]
		if mul.op != "Mul" || len(mul.in) != 2 || !(mul.in[0] == x && mul.in[1] == y || mul.in[0] == y && mul.in[1] == x) {
			continue
		}
		*mul = node{op: "Swish", in: []string{x}, out: mul.out, attrs: map[string]attr{}}
		gone[i] = true
	}
	kept := m.nodes[:0]
	for i, n := range m.nodes {
		if !gone[i] {
			kept = append(kept, n)
		}
	}
	m.nodes = kept
}

func valueName(b []byte) string {
	w := wire{b: b}
	for {
		f, t, ok := w.next()
		if !ok {
			return ""
		}
		if f == 1 && t == 2 {
			return string(w.bytes())
		}
		w.skip(t)
	}
}

func parseNode(b []byte) (node, error) {
	n := node{attrs: map[string]attr{}}
	w := wire{b: b}
	for {
		f, t, ok := w.next()
		if !ok {
			break
		}
		switch {
		case f == 1 && t == 2:
			n.in = append(n.in, string(w.bytes()))
		case f == 2 && t == 2:
			n.out = append(n.out, string(w.bytes()))
		case f == 4 && t == 2:
			n.op = string(w.bytes())
		case f == 5 && t == 2:
			name, a, err := parseAttr(w.bytes())
			if err != nil {
				return n, err
			}
			n.attrs[name] = a
		case f == 7 && t == 2:
			if d := string(w.bytes()); d != "" && d != "ai.onnx" {
				return n, fmt.Errorf("onnx: operator domain %q", d)
			}
		default:
			w.skip(t)
		}
	}
	return n, w.err
}

func parseAttr(b []byte) (string, attr, error) {
	var name string
	var a attr
	w := wire{b: b}
	for {
		f, t, ok := w.next()
		if !ok {
			break
		}
		switch {
		case f == 1 && t == 2:
			name = string(w.bytes())
		case f == 2 && t == 5:
			a.f = math.Float32frombits(w.fixed32())
		case f == 3 && t == 0:
			a.i = int64(w.varint())
		case f == 8:
			a.ints = w.varints(t, a.ints)
		default:
			w.skip(t)
		}
	}
	return name, a, w.err
}

// ONNX tensor element types read here.
const (
	typeFloat = 1
	typeInt64 = 7
)

func parseTensor(b []byte) (string, *Tensor, error) {
	var name string
	var dims, ints []int64
	var raw []byte
	var floats []float32
	dtype := int64(0)
	w := wire{b: b}
	for {
		f, t, ok := w.next()
		if !ok {
			break
		}
		switch {
		case f == 1:
			dims = w.varints(t, dims)
		case f == 2 && t == 0:
			dtype = int64(w.varint())
		case f == 4 && t == 2: // packed float_data
			p := w.bytes()
			for i := 0; i+4 <= len(p); i += 4 {
				floats = append(floats, math.Float32frombits(binary.LittleEndian.Uint32(p[i:])))
			}
		case f == 4 && t == 5:
			floats = append(floats, math.Float32frombits(w.fixed32()))
		case f == 7:
			ints = w.varints(t, ints)
		case f == 8 && t == 2:
			name = string(w.bytes())
		case f == 9 && t == 2:
			raw = w.bytes()
		case f == 14 && t == 0:
			if w.varint() != 0 {
				return "", nil, errors.New("onnx: weights kept outside the model file")
			}
		default:
			w.skip(t)
		}
	}
	if w.err != nil {
		return "", nil, w.err
	}
	shape := make([]int, len(dims))
	for i, d := range dims {
		if d < 0 || d > 1<<30 {
			return "", nil, fmt.Errorf("onnx: tensor %s: dimension %d", name, d)
		}
		shape[i] = int(d)
	}
	n := size(shape)
	data := make([]float32, n)
	switch dtype {
	case typeFloat:
		switch {
		case raw != nil:
			if len(raw) != 4*n {
				return "", nil, fmt.Errorf("onnx: tensor %s: %d bytes for %d values", name, len(raw), n)
			}
			for i := range data {
				data[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
			}
		case len(floats) == n:
			copy(data, floats)
		default:
			return "", nil, fmt.Errorf("onnx: tensor %s: %d values for %d", name, len(floats), n)
		}
	case typeInt64: // shapes and axes, kept as floats (whole numbers this small are exact)
		switch {
		case raw != nil && len(raw) == 8*n:
			for i := range data {
				data[i] = float32(int64(binary.LittleEndian.Uint64(raw[8*i:])))
			}
		case len(ints) == n:
			for i, v := range ints {
				data[i] = float32(v)
			}
		default:
			return "", nil, fmt.Errorf("onnx: tensor %s: bad int64 data", name)
		}
	default:
		return "", nil, fmt.Errorf("onnx: tensor %s: element type %d", name, dtype)
	}
	return name, &Tensor{Shape: shape, Data: data}, nil
}

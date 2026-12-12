package vocals

import (
	"fmt"
	"math"
)

// This file runs a Model: the operators the models use (YAMNet, a MobileNet: depthwise and pointwise
// convolutions; then small dense classifiers; and those of Discogs-EffNet, an EfficientNet, used
// before: swish, squeeze and excitation), on the CPU in plain Go, one input at a time.

// Session runs a model, reusing the buffers of values no longer needed: one goroutine's.
type Session struct {
	m    *Model
	pool map[int][][]float32
	want map[string]bool
	use  []bool         // nodes needed for want
	last map[string]int // value → the last node needed that reads it
}

// NewSession prepares to compute the outputs named (the model's own when none).
func (m *Model) NewSession(want ...string) (*Session, error) {
	if len(want) == 0 {
		want = m.outputs
	}
	s := &Session{m: m, pool: map[int][][]float32{}, want: map[string]bool{}, use: make([]bool, len(m.nodes)), last: map[string]int{}}
	need := map[string]bool{}
	for _, w := range want {
		s.want[w] = true
		need[w] = true
	}
	for i := len(m.nodes) - 1; i >= 0; i-- {
		n := &m.nodes[i]
		for _, o := range n.out {
			if need[o] {
				s.use[i] = true
			}
		}
		if s.use[i] {
			if _, ok := ops[n.op]; !ok {
				return nil, fmt.Errorf("onnx: operator %s is not supported", n.op)
			}
			for _, in := range n.in {
				need[in] = true
			}
		}
	}
	made := map[string]bool{}
	for _, in := range m.inputs {
		made[in] = true
	}
	for i := range m.nodes {
		if !s.use[i] {
			continue
		}
		for _, in := range m.nodes[i].in {
			if in != "" && !made[in] && m.consts[in] == nil {
				return nil, fmt.Errorf("onnx: %s is read before it is made", in)
			}
			s.last[in] = i
		}
		for _, o := range m.nodes[i].out {
			made[o] = true
		}
	}
	for w := range s.want {
		if !made[w] && m.consts[w] == nil {
			return nil, fmt.Errorf("onnx: no output %s", w)
		}
	}
	return s, nil
}

func (s *Session) alloc(n int) []float32 {
	if l := s.pool[n]; len(l) > 0 {
		b := l[len(l)-1]
		s.pool[n] = l[:len(l)-1]
		return b
	}
	return make([]float32, n)
}

func (s *Session) free(b []float32) {
	if len(s.pool[len(b)]) < 4 {
		s.pool[len(b)] = append(s.pool[len(b)], b)
	}
}

// Run computes the outputs from inputs (which are only read). What it returns is the caller's.
func (s *Session) Run(inputs map[string]*Tensor) (map[string]*Tensor, error) {
	vals := make(map[string]*Tensor, len(inputs)+8)
	mine := map[string]bool{} // values made here, whose buffers can be reused
	for k, v := range inputs {
		vals[k] = v
	}
	for i := range s.m.nodes {
		if !s.use[i] {
			continue
		}
		n := &s.m.nodes[i]
		args := make([]*Tensor, len(n.in))
		for j, name := range n.in {
			if name == "" {
				continue
			}
			if t := vals[name]; t != nil {
				args[j] = t
			} else if t := s.m.consts[name]; t != nil {
				args[j] = t
			} else {
				return nil, fmt.Errorf("onnx: %s: no value %s", n.op, name)
			}
		}
		out, err := ops[n.op](s, n, args)
		if err != nil {
			return nil, fmt.Errorf("onnx: %s: %w", n.op, err)
		}
		vals[n.out[0]] = out
		mine[n.out[0]] = true
		for _, name := range n.in {
			if s.last[name] == i && mine[name] && !s.want[name] && vals[name] != nil { // a value read twice is let go once
				s.free(vals[name].Data)
				delete(vals, name)
			}
		}
	}
	res := make(map[string]*Tensor, len(s.want))
	for w := range s.want {
		t := vals[w]
		if t == nil {
			t = s.m.consts[w]
		}
		if mine[w] { // not one of the session's buffers any more
			t = &Tensor{Shape: t.Shape, Data: append([]float32(nil), t.Data...)}
			s.free(vals[w].Data)
		}
		res[w] = t
	}
	return res, nil
}

type op func(s *Session, n *node, in []*Tensor) (*Tensor, error)

var ops map[string]op

func init() {
	ops = map[string]op{
		"Conv": conv, "Gemm": gemm, "MatMul": matmul,
		"Sigmoid": sigmoidOp, "Swish": swish, "Relu": relu,
		"Mul": elementwise(true), "Add": elementwise(false),
		"GlobalAveragePool": globalAveragePool, "Softmax": softmax,
		"Unsqueeze": unsqueeze, "Squeeze": squeeze, "Reshape": reshape, "Flatten": flatten, "Identity": identity,
	}
}

func (s *Session) like(t *Tensor, shape []int) *Tensor {
	out := &Tensor{Shape: shape, Data: s.alloc(len(t.Data))}
	copy(out.Data, t.Data)
	return out
}

func identity(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	return s.like(in[0], in[0].Shape), nil
}

func unsqueeze(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	axes := n.ints("axes")
	if len(in) > 1 && in[1] != nil { // opset 13: axes as an input
		axes = axes[:0]
		for _, v := range in[1].Data {
			axes = append(axes, int64(v))
		}
	}
	rank := len(in[0].Shape) + len(axes)
	ones := make([]bool, rank)
	for _, a := range axes {
		if a < 0 {
			a += int64(rank)
		}
		if a < 0 || a >= int64(rank) {
			return nil, fmt.Errorf("axis %d", a)
		}
		ones[a] = true
	}
	shape := make([]int, 0, rank)
	j := 0
	for i := range rank {
		if ones[i] {
			shape = append(shape, 1)
		} else {
			shape = append(shape, in[0].Shape[j])
			j++
		}
	}
	return s.like(in[0], shape), nil
}

// axesOf is a node's axes: from its second input (opset 13 on) or its attribute.
func axesOf(n *node, in []*Tensor) []int64 {
	if len(in) > 1 && in[1] != nil {
		axes := make([]int64, len(in[1].Data))
		for i, v := range in[1].Data {
			axes[i] = int64(v)
		}
		return axes
	}
	return n.ints("axes")
}

func squeeze(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	shape := in[0].Shape
	drop := make([]bool, len(shape))
	axes := axesOf(n, in)
	if len(axes) == 0 { // every axis of 1
		for i, d := range shape {
			drop[i] = d == 1
		}
	}
	for _, a := range axes {
		if a < 0 {
			a += int64(len(shape))
		}
		if a < 0 || a >= int64(len(shape)) || shape[a] != 1 {
			return nil, fmt.Errorf("axis %d of %v", a, shape)
		}
		drop[a] = true
	}
	out := make([]int, 0, len(shape))
	for i, d := range shape {
		if !drop[i] {
			out = append(out, d)
		}
	}
	return s.like(in[0], out), nil
}

// reshape gives the values the shape of its second input: 0 keeps that axis (allowzero is not
// supported), -1 is what the others leave.
func reshape(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	if len(in) < 2 || in[1] == nil {
		return nil, fmt.Errorf("no shape")
	}
	if n.int("allowzero", 0) != 0 {
		return nil, fmt.Errorf("allowzero")
	}
	shape := make([]int, len(in[1].Data))
	known, free := 1, -1
	for i, v := range in[1].Data {
		switch d := int(v); {
		case d == 0 && i < len(in[0].Shape):
			shape[i] = in[0].Shape[i]
		case d == -1 && free < 0:
			free = i
			continue
		case d < 1:
			return nil, fmt.Errorf("shape %v", in[1].Data)
		default:
			shape[i] = d
		}
		known *= shape[i]
	}
	if free >= 0 && known > 0 {
		shape[free] = len(in[0].Data) / known
	}
	if size(shape) != len(in[0].Data) {
		return nil, fmt.Errorf("%v as %v", in[0].Shape, in[1].Data)
	}
	return s.like(in[0], shape), nil
}

func flatten(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	axis := int(n.int("axis", 1))
	if axis < 0 {
		axis += len(in[0].Shape)
	}
	if axis < 0 || axis > len(in[0].Shape) {
		return nil, fmt.Errorf("axis %d", axis)
	}
	return s.like(in[0], []int{size(in[0].Shape[:axis]), size(in[0].Shape[axis:])}), nil
}

// Element by element, each loop written out: a function called for each element would take longer
// than the work.

func sigmoidOp(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	out := s.alloc(len(in[0].Data))
	for i, v := range in[0].Data {
		out[i] = 1 / (1 + exp32(-v))
	}
	return &Tensor{Shape: in[0].Shape, Data: out}, nil
}

// swish is x·sigmoid(x), a Sigmoid and the Mul of its input by it made one (fuse).
func swish(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	out := s.alloc(len(in[0].Data))
	out = out[:len(in[0].Data)]
	for i, v := range in[0].Data {
		// exp32(-v), written out here: as a call it takes a third of the time.
		x := min(max(-v, -87), 88)
		k := x * log2e
		if k < 0 {
			k -= 0.5
		} else {
			k += 0.5
		}
		ki := int32(k)
		kf := float32(ki)
		r := x - kf*ln2hi - kf*ln2lo
		p := 1 + r*(1+r*(1.0/2+r*(1.0/6+r*(1.0/24+r*(1.0/120+r*(1.0/720))))))
		out[i] = v / (1 + p*math.Float32frombits(uint32(ki+127)<<23))
	}
	return &Tensor{Shape: in[0].Shape, Data: out}, nil
}

func relu(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	out := s.alloc(len(in[0].Data))
	for i, v := range in[0].Data {
		out[i] = max(v, 0)
	}
	return &Tensor{Shape: in[0].Shape, Data: out}, nil
}

const (
	log2e = 1.442695040888963
	ln2hi = 0.693145751953125
	ln2lo = 1.428606765330187e-06
)

// exp32 is e to the x, to about float32's precision: 2 to a whole power, times a polynomial for the
// rest (|r| ≤ ln 2 / 2).
func exp32(x float32) float32 {
	if x > 88 {
		x = 88
	} else if x < -87 {
		return 0
	}
	k := x * log2e
	if k < 0 {
		k -= 0.5
	} else {
		k += 0.5
	}
	ki := int32(k)
	kf := float32(ki)
	r := x - kf*ln2hi - kf*ln2lo
	p := 1 + r*(1+r*(1.0/2+r*(1.0/6+r*(1.0/24+r*(1.0/120+r*(1.0/720))))))
	return p * math.Float32frombits(uint32(ki+127)<<23)
}

// elementwise multiplies (mul) or adds two tensors element by element, broadcasting as NumPy does.
func elementwise(mul bool) op {
	f := func(a, b float32) float32 {
		if mul {
			return a * b
		}
		return a + b
	}
	return func(s *Session, n *node, in []*Tensor) (*Tensor, error) {
		a, b := in[0], in[1]
		if sameShape(a.Shape, b.Shape) {
			out := s.alloc(len(a.Data))
			bd := b.Data[:len(a.Data)]
			if mul {
				for i, v := range a.Data {
					out[i] = v * bd[i]
				}
			} else {
				for i, v := range a.Data {
					out[i] = v + bd[i]
				}
			}
			return &Tensor{Shape: a.Shape, Data: out}, nil
		}
		shape, err := broadcast(a.Shape, b.Shape)
		if err != nil {
			return nil, err
		}
		out := s.alloc(size(shape))
		// The usual cases fast: one side a value per channel ([N,C,1,1] against [N,C,H,W]) or per
		// column (a bias [K] against [M,K]); both operations are commutative.
		big, small := a, b
		if len(small.Data) > len(big.Data) {
			big, small = small, big
		}
		if len(big.Data) == len(out) {
			if inner, ok := perLeading(big.Shape, small.Shape); ok {
				for i, sv := range small.Data {
					o, x := out[i*inner:(i+1)*inner], big.Data[i*inner:(i+1)*inner]
					o = o[:len(x)]
					if mul {
						for j, v := range x {
							o[j] = v * sv
						}
					} else {
						for j, v := range x {
							o[j] = v + sv
						}
					}
				}
				return &Tensor{Shape: shape, Data: out}, nil
			}
			if perTrailing(big.Shape, small.Shape) {
				k := len(small.Data)
				for i := 0; i < len(out); i += k {
					o, x := out[i:i+k], big.Data[i:i+k]
					for j, sv := range small.Data {
						o[j] = f(x[j], sv)
					}
				}
				return &Tensor{Shape: shape, Data: out}, nil
			}
		}
		sa, sb := strides(a.Shape, shape), strides(b.Shape, shape)
		idx := make([]int, len(shape))
		for i := range out {
			ia, ib, r := 0, 0, i
			for d := len(shape) - 1; d >= 0; d-- {
				idx[d] = r % shape[d]
				r /= shape[d]
				ia += idx[d] * sa[d]
				ib += idx[d] * sb[d]
			}
			out[i] = f(a.Data[ia], b.Data[ib])
		}
		return &Tensor{Shape: shape, Data: out}, nil
	}
}

func sameShape(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func broadcast(a, b []int) ([]int, error) {
	n := max(len(a), len(b))
	out := make([]int, n)
	for i := range n {
		da, db := 1, 1
		if j := len(a) - n + i; j >= 0 {
			da = a[j]
		}
		if j := len(b) - n + i; j >= 0 {
			db = b[j]
		}
		switch {
		case da == db || db == 1:
			out[i] = da
		case da == 1:
			out[i] = db
		default:
			return nil, fmt.Errorf("shapes %v and %v do not broadcast", a, b)
		}
	}
	return out, nil
}

// strides of a tensor of shape s read as one of shape to (broadcast): 0 where it repeats.
func strides(s, to []int) []int {
	st := make([]int, len(to))
	acc := 1
	for i := len(to) - 1; i >= 0; i-- {
		j := len(s) - len(to) + i
		if j >= 0 && s[j] != 1 {
			st[i] = acc
			acc *= s[j]
		}
	}
	return st
}

// perLeading reports whether small is big's leading dimensions followed by ones (one value for
// each run of inner elements of big), and the run's length.
func perLeading(big, small []int) (int, bool) {
	if len(small) != len(big) {
		return 0, false
	}
	k := len(big)
	for k > 0 && small[k-1] == 1 {
		k--
	}
	for i := range k {
		if small[i] != big[i] {
			return 0, false
		}
	}
	return size(big[k:]), true
}

// perTrailing reports whether small is big's trailing dimensions (as a bias row).
func perTrailing(big, small []int) bool {
	for len(small) > 0 && small[0] == 1 {
		small = small[1:]
	}
	if len(small) == 0 || len(small) > len(big) {
		return false
	}
	return sameShape(big[len(big)-len(small):], small)
}

func globalAveragePool(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	x := in[0]
	if len(x.Shape) < 3 {
		return nil, fmt.Errorf("shape %v", x.Shape)
	}
	outer, inner := x.Shape[0]*x.Shape[1], size(x.Shape[2:])
	out := s.alloc(outer)
	for i := range outer {
		var sum float64
		for _, v := range x.Data[i*inner : (i+1)*inner] {
			sum += float64(v)
		}
		out[i] = float32(sum / float64(inner))
	}
	shape := append([]int{x.Shape[0], x.Shape[1]}, make([]int, len(x.Shape)-2)...)
	for i := 2; i < len(shape); i++ {
		shape[i] = 1
	}
	return &Tensor{Shape: shape, Data: out}, nil
}

func softmax(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	x := in[0]
	axis := int(n.int("axis", -1))
	if axis < 0 {
		axis += len(x.Shape)
	}
	if axis != len(x.Shape)-1 {
		return nil, fmt.Errorf("axis %d of %v", axis, x.Shape)
	}
	k := x.Shape[axis]
	out := s.alloc(len(x.Data))
	for i := 0; i < len(out); i += k {
		row, o := x.Data[i:i+k], out[i:i+k]
		top := row[0]
		for _, v := range row {
			top = max(top, v)
		}
		var sum float64
		for j, v := range row {
			e := math.Exp(float64(v - top))
			o[j] = float32(e)
			sum += e
		}
		for j := range o {
			o[j] = float32(float64(o[j]) / sum)
		}
	}
	return &Tensor{Shape: x.Shape, Data: out}, nil
}

// matmul multiplies two matrices: [M,K] by [K,N].
func matmul(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	a, b := in[0], in[1]
	if len(a.Shape) != 2 || len(b.Shape) != 2 || a.Shape[1] != b.Shape[0] {
		return nil, fmt.Errorf("shapes %v and %v", a.Shape, b.Shape)
	}
	M, K, N := a.Shape[0], a.Shape[1], b.Shape[1]
	out := s.alloc(M * N)
	clear(out)
	for i := range M {
		o := out[i*N : (i+1)*N]
		for k, av := range a.Data[i*K : (i+1)*K] {
			for j, bv := range b.Data[k*N : (k+1)*N] {
				o[j] += av * bv
			}
		}
	}
	return &Tensor{Shape: []int{M, N}, Data: out}, nil
}

// gemm is alpha·A·B + beta·C, A and B maybe transposed, C broadcast.
func gemm(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	a, b := in[0], in[1]
	if len(a.Shape) != 2 || len(b.Shape) != 2 {
		return nil, fmt.Errorf("shapes %v and %v", a.Shape, b.Shape)
	}
	ta, tb := n.int("transA", 0) != 0, n.int("transB", 0) != 0
	alpha, beta := n.float("alpha", 1), n.float("beta", 1)
	M, K := a.Shape[0], a.Shape[1]
	if ta {
		M, K = K, M
	}
	K2, N := b.Shape[0], b.Shape[1]
	if tb {
		K2, N = N, K2
	}
	if K != K2 {
		return nil, fmt.Errorf("shapes %v and %v", a.Shape, b.Shape)
	}
	at := func(i, k int) float32 {
		if ta {
			return a.Data[k*M+i]
		}
		return a.Data[i*K+k]
	}
	bt := func(k, j int) float32 {
		if tb {
			return b.Data[j*K+k]
		}
		return b.Data[k*N+j]
	}
	out := s.alloc(M * N)
	var c *Tensor
	var cs []int
	if len(in) > 2 && in[2] != nil {
		c = in[2]
		if _, err := broadcast([]int{M, N}, c.Shape); err != nil {
			return nil, err
		}
		cs = strides(c.Shape, []int{M, N})
	}
	for i := range M {
		for j := range N {
			var sum float32
			for k := range K {
				sum += at(i, k) * bt(k, j)
			}
			v := alpha * sum
			if c != nil {
				v += beta * c.Data[i*cs[0]+j*cs[1]]
			}
			out[i*N+j] = v
		}
	}
	return &Tensor{Shape: []int{M, N}, Data: out}, nil
}

// conv is a 2-D convolution over [N,C,H,W] with weights [M,C/group,KH,KW] and a bias [M].
func conv(s *Session, n *node, in []*Tensor) (*Tensor, error) {
	x, w := in[0], in[1]
	if len(x.Shape) != 4 || len(w.Shape) != 4 {
		return nil, fmt.Errorf("shapes %v and %v", x.Shape, w.Shape)
	}
	N, C, H, W := x.Shape[0], x.Shape[1], x.Shape[2], x.Shape[3]
	M, Cg, KH, KW := w.Shape[0], w.Shape[1], w.Shape[2], w.Shape[3]
	g := int(n.int("group", 1))
	sh, sw := 1, 1
	if st := n.ints("strides"); len(st) == 2 {
		sh, sw = int(st[0]), int(st[1])
	}
	var pt, pl, pb, pr int
	if p := n.ints("pads"); len(p) == 4 {
		pt, pl, pb, pr = int(p[0]), int(p[1]), int(p[2]), int(p[3])
	}
	for _, d := range n.ints("dilations") {
		if d != 1 {
			return nil, fmt.Errorf("dilation %d", d)
		}
	}
	if s := n.attrs["auto_pad"]; s.i != 0 || len(s.ints) > 0 {
		return nil, fmt.Errorf("auto_pad")
	}
	if g < 1 || C != Cg*g || M%g != 0 || sh < 1 || sw < 1 {
		return nil, fmt.Errorf("shapes %v and %v in %d groups", x.Shape, w.Shape, g)
	}
	OH, OW := (H+pt+pb-KH)/sh+1, (W+pl+pr-KW)/sw+1
	if OH < 1 || OW < 1 {
		return nil, fmt.Errorf("no output for %v", x.Shape)
	}
	var bias []float32
	if len(in) > 2 && in[2] != nil {
		if len(in[2].Data) != M {
			return nil, fmt.Errorf("bias %v", in[2].Shape)
		}
		bias = in[2].Data
	}
	out := s.alloc(N * M * OH * OW)
	if KH == 1 && KW == 1 && sh == 1 && sw == 1 && pt+pl+pb+pr == 0 && g == 1 {
		for b := range N {
			pointwise(out[b*M*H*W:(b+1)*M*H*W], x.Data[b*C*H*W:(b+1)*C*H*W], w.Data, bias, M, C, H*W)
		}
		return &Tensor{Shape: []int{N, M, OH, OW}, Data: out}, nil
	}
	if g == C && M == C && KH == KW {
		for b := range N {
			s.depthwise(out[b*M*OH*OW:(b+1)*M*OH*OW], x.Data[b*C*H*W:(b+1)*C*H*W], w.Data, bias, C, H, W, KH, sh, sw, pt, pl, pb, pr, OH, OW)
		}
		return &Tensor{Shape: []int{N, M, OH, OW}, Data: out}, nil
	}
	Mg := M / g
	for b := range N {
		for m := range M {
			o := out[((b*M)+m)*OH*OW : ((b*M)+m+1)*OH*OW]
			bv := float32(0)
			if bias != nil {
				bv = bias[m]
			}
			for i := range o {
				o[i] = bv
			}
			gi := m / Mg
			for ci := range Cg {
				c := gi*Cg + ci
				xin := x.Data[((b*C)+c)*H*W : ((b*C)+c+1)*H*W]
				for kh := range KH {
					for kw := range KW {
						wv := w.Data[((m*Cg+ci)*KH+kh)*KW+kw]
						// The outputs whose input column is inside the image.
						lo := max(0, ceilDiv(pl-kw, sw))
						hi := min(OW, floorDiv(W-1+pl-kw, sw)+1)
						if lo >= hi {
							continue
						}
						for oh := range OH {
							ih := oh*sh - pt + kh
							if ih < 0 || ih >= H {
								continue
							}
							row, orow := xin[ih*W:(ih+1)*W], o[oh*OW:(oh+1)*OW]
							if sw == 1 {
								src := row[lo-pl+kw : hi-pl+kw]
								dst := orow[lo:hi]
								for i, v := range src {
									dst[i] += wv * v
								}
							} else {
								for ow := lo; ow < hi; ow++ {
									orow[ow] += wv * row[ow*sw-pl+kw]
								}
							}
						}
					}
				}
			}
		}
	}
	return &Tensor{Shape: []int{N, M, OH, OW}, Data: out}, nil
}

// depthwise is a convolution of each channel by its own K×K kernel: the image padded once, each
// output summed in a register.
func (s *Session) depthwise(out, x, w, bias []float32, C, H, W, K, sh, sw, pt, pl, pb, pr, OH, OW int) {
	Hp, Wp := H+pt+pb, W+pl+pr
	pad := s.alloc(Hp * Wp)
	defer s.free(pad)
	for c := range C {
		clear(pad)
		img := x[c*H*W : (c+1)*H*W]
		for ih := range H {
			copy(pad[(ih+pt)*Wp+pl:], img[ih*W:(ih+1)*W])
		}
		wk := w[c*K*K : (c+1)*K*K]
		bv := float32(0)
		if bias != nil {
			bv = bias[c]
		}
		o := out[c*OH*OW : (c+1)*OH*OW]
		for oh := range OH {
			orow := o[oh*OW : (oh+1)*OW]
			for ow := range orow {
				acc := bv
				at := oh*sh*Wp + ow*sw
				for kh := range K {
					wr := wk[kh*K : (kh+1)*K]
					row := pad[at+kh*Wp:][:len(wr)]
					for kw, wv := range wr {
						acc += wv * row[kw]
					}
				}
				orow[ow] = acc
			}
		}
	}
}

func ceilDiv(a, b int) int {
	if a <= 0 {
		return -((-a) / b)
	}
	return (a + b - 1) / b
}

func floorDiv(a, b int) int {
	if a >= 0 {
		return a / b
	}
	return -((-a + b - 1) / b)
}

// pointwise is a 1×1 convolution, out[M][P] = bias + w[M][C] · x[C][P]: most of the model's work.
// Two outputs and four inputs at a time, over a stretch of P that stays in the cache.
func pointwise(out, x, w, bias []float32, M, C, P int) {
	const tile = 512
	for p0 := 0; p0 < P; p0 += tile {
		p1 := min(p0+tile, P)
		m := 0
		for ; m+2 <= M; m += 2 {
			o0, o1 := out[m*P+p0:m*P+p1], out[(m+1)*P+p0:(m+1)*P+p1]
			o1 = o1[:len(o0)]
			b0, b1 := float32(0), float32(0)
			if bias != nil {
				b0, b1 = bias[m], bias[m+1]
			}
			for i := range o0 {
				o0[i], o1[i] = b0, b1
			}
			w0, w1 := w[m*C:(m+1)*C], w[(m+1)*C:(m+2)*C]
			c := 0
			for ; c+4 <= C; c += 4 {
				x0 := x[c*P+p0 : c*P+p1]
				x1 := x[(c+1)*P+p0 : (c+1)*P+p1][:len(x0)]
				x2 := x[(c+2)*P+p0 : (c+2)*P+p1][:len(x0)]
				x3 := x[(c+3)*P+p0 : (c+3)*P+p1][:len(x0)]
				a0, a1, a2, a3 := w0[c], w0[c+1], w0[c+2], w0[c+3]
				d0, d1, d2, d3 := w1[c], w1[c+1], w1[c+2], w1[c+3]
				o0 := o0[:len(x0)]
				o1 := o1[:len(x0)]
				for i, v0 := range x0 {
					v1, v2, v3 := x1[i], x2[i], x3[i]
					o0[i] += a0*v0 + a1*v1 + a2*v2 + a3*v3
					o1[i] += d0*v0 + d1*v1 + d2*v2 + d3*v3
				}
			}
			for ; c < C; c++ {
				xc := x[c*P+p0 : c*P+p1]
				a, d := w0[c], w1[c]
				for i, v := range xc {
					o0[i] += a * v
					o1[i] += d * v
				}
			}
		}
		for ; m < M; m++ {
			o := out[m*P+p0 : m*P+p1]
			bv := float32(0)
			if bias != nil {
				bv = bias[m]
			}
			for i := range o {
				o[i] = bv
			}
			for c := range C {
				wv := w[m*C+c]
				for i, v := range x[c*P+p0 : c*P+p1] {
					o[i] += wv * v
				}
			}
		}
	}
}

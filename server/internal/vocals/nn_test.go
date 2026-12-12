package vocals

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
)

// pb writes protocol buffers, enough to make ONNX models for the tests.
type pb []byte

func (b pb) varint(v uint64) pb { return binary.AppendUvarint(b, v) }
func (b pb) key(f, t int) pb    { return b.varint(uint64(f<<3 | t)) }
func (b pb) msg(f int, m []byte) pb {
	return append(b.key(f, 2).varint(uint64(len(m))), m...)
}
func (b pb) str(f int, s string) pb { return b.msg(f, []byte(s)) }
func (b pb) int(f int, v int64) pb  { return b.key(f, 0).varint(uint64(v)) }
func (b pb) f32(f int, v float32) pb {
	return binary.LittleEndian.AppendUint32(b.key(f, 5), math.Float32bits(v))
}
func (b pb) ints(f int, v []int64) pb {
	var p pb
	for _, x := range v {
		p = p.varint(uint64(x))
	}
	return b.msg(f, p)
}

// onnxNode is a node: its operator, inputs, outputs and attributes (int64, []int64 or float32).
func onnxNode(op string, in, out []string, attrs map[string]any) []byte {
	var n pb
	for _, s := range in {
		n = n.str(1, s)
	}
	for _, s := range out {
		n = n.str(2, s)
	}
	n = n.str(4, op)
	for k, v := range attrs {
		a := pb(nil).str(1, k)
		switch v := v.(type) {
		case int64:
			a = a.int(3, v)
		case []int64:
			a = a.ints(8, v)
		case float32:
			a = a.f32(2, v)
		}
		n = n.msg(5, a)
	}
	return n
}

func onnxTensor(name string, shape []int, data []float32) []byte {
	dims := make([]int64, len(shape))
	for i, d := range shape {
		dims[i] = int64(d)
	}
	raw := make([]byte, 0, 4*len(data))
	for _, v := range data {
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(v))
	}
	return pb(nil).ints(1, dims).int(2, typeFloat).str(8, name).msg(9, raw)
}

type onnxConst struct {
	name  string
	shape []int
	data  []float32
}

func onnxModel(nodes [][]byte, consts []onnxConst, inputs, outputs []string) []byte {
	var g pb
	for _, n := range nodes {
		g = g.msg(1, n)
	}
	g = g.str(2, "test")
	for _, c := range consts {
		g = g.msg(5, onnxTensor(c.name, c.shape, c.data))
	}
	for _, in := range inputs {
		g = g.msg(11, pb(nil).str(1, in))
	}
	for _, o := range outputs {
		g = g.msg(12, pb(nil).str(1, o))
	}
	return pb(nil).int(1, 7).str(2, "kanade-test").msg(7, g)
}

func randoms(r *rand.Rand, n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(r.NormFloat64())
	}
	return out
}

// naiveConv is a convolution as its definition says, to check conv's fast ways against.
func naiveConv(x []float32, N, C, H, W int, w []float32, M, KH, KW int, b []float32, g, sh, sw, pt, pl, pb, pr int) []float32 {
	OH, OW := (H+pt+pb-KH)/sh+1, (W+pl+pr-KW)/sw+1
	Cg, Mg := C/g, M/g
	out := make([]float32, N*M*OH*OW)
	for n := range N {
		for m := range M {
			for oh := range OH {
				for ow := range OW {
					var sum float64
					if b != nil {
						sum = float64(b[m])
					}
					for ci := range Cg {
						c := m/Mg*Cg + ci
						for kh := range KH {
							for kw := range KW {
								ih, iw := oh*sh-pt+kh, ow*sw-pl+kw
								if ih < 0 || ih >= H || iw < 0 || iw >= W {
									continue
								}
								sum += float64(x[((n*C+c)*H+ih)*W+iw]) * float64(w[((m*Cg+ci)*KH+kh)*KW+kw])
							}
						}
					}
					out[((n*M+m)*OH+oh)*OW+ow] = float32(sum)
				}
			}
		}
	}
	return out
}

func near(t *testing.T, what string, got, want []float32, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", what, len(got), len(want))
	}
	for i := range got {
		if d := math.Abs(float64(got[i] - want[i])); d > tol*max(1, math.Abs(float64(want[i]))) || math.IsNaN(float64(got[i])) {
			t.Fatalf("%s[%d] = %v, want %v", what, i, got[i], want[i])
		}
	}
}

func run1(t *testing.T, n node, consts map[string]*Tensor, in map[string]*Tensor) *Tensor {
	t.Helper()
	inputs := []string{}
	for k := range in {
		inputs = append(inputs, k)
	}
	m := &Model{nodes: []node{n}, consts: consts, inputs: inputs, outputs: n.out}
	s, err := m.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Run(in)
	if err != nil {
		t.Fatal(err)
	}
	return out[n.out[0]]
}

// Each way conv takes (1×1, a kernel per channel, the general one) gives what the definition says.
func TestConvMatchesDefinition(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, tc := range []struct {
		name                           string
		N, C, H, W, M, K, g, s, p, pad int
	}{
		{"pointwise", 2, 13, 7, 9, 7, 1, 1, 1, 0, 0}, // odd counts: the blocks' leftovers
		{"pointwise wide", 1, 8, 40, 30, 4, 1, 1, 1, 0, 0},
		{"depthwise 3", 1, 6, 9, 7, 6, 3, 6, 1, 1, 0},
		{"depthwise 5 stride 2", 1, 4, 11, 10, 4, 5, 4, 2, 2, 0},
		{"stem", 1, 1, 16, 12, 5, 3, 1, 2, 1, 0},
		{"grouped", 2, 6, 6, 5, 4, 3, 2, 1, 1, 0},
		{"no padding", 1, 3, 8, 8, 2, 3, 1, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := randoms(r, tc.N*tc.C*tc.H*tc.W)
			w := randoms(r, tc.M*(tc.C/tc.g)*tc.K*tc.K)
			b := randoms(r, tc.M)
			want := naiveConv(x, tc.N, tc.C, tc.H, tc.W, w, tc.M, tc.K, tc.K, b, tc.g, tc.s, tc.s, tc.p, tc.p, tc.p, tc.p)
			n := node{op: "Conv", in: []string{"x", "w", "b"}, out: []string{"y"}, attrs: map[string]attr{
				"group": {i: int64(tc.g)}, "strides": {ints: []int64{int64(tc.s), int64(tc.s)}},
				"pads": {ints: []int64{int64(tc.p), int64(tc.p), int64(tc.p), int64(tc.p)}}, "kernel_shape": {ints: []int64{int64(tc.K), int64(tc.K)}}}}
			got := run1(t, n, map[string]*Tensor{"w": {Shape: []int{tc.M, tc.C / tc.g, tc.K, tc.K}, Data: w}, "b": {Shape: []int{tc.M}, Data: b}},
				map[string]*Tensor{"x": {Shape: []int{tc.N, tc.C, tc.H, tc.W}, Data: x}})
			near(t, "conv", got.Data, want, 1e-4)
		})
	}
}

func TestElementwiseAndPooling(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	x := randoms(r, 2*3*4*5)
	ch := randoms(r, 2*3)
	bias := randoms(r, 5)
	shape := []int{2, 3, 4, 5}
	got := run1(t, node{op: "Mul", in: []string{"x", "c"}, out: []string{"y"}}, map[string]*Tensor{"c": {Shape: []int{2, 3, 1, 1}, Data: ch}},
		map[string]*Tensor{"x": {Shape: shape, Data: x}})
	want := make([]float32, len(x))
	for i := range x {
		want[i] = x[i] * ch[i/20]
	}
	near(t, "per channel", got.Data, want, 1e-6)
	// The other way round, and a bias on the last dimension.
	got = run1(t, node{op: "Add", in: []string{"b", "x"}, out: []string{"y"}}, map[string]*Tensor{"b": {Shape: []int{5}, Data: bias}},
		map[string]*Tensor{"x": {Shape: shape, Data: x}})
	for i := range x {
		want[i] = x[i] + bias[i%5]
	}
	near(t, "bias", got.Data, want, 1e-6)
	// A broadcast neither way above: [2,1,4,1] by [1,3,1,5].
	a, b := randoms(r, 8), randoms(r, 15)
	got = run1(t, node{op: "Mul", in: []string{"a", "b"}, out: []string{"y"}}, map[string]*Tensor{"b": {Shape: []int{1, 3, 1, 5}, Data: b}},
		map[string]*Tensor{"a": {Shape: []int{2, 1, 4, 1}, Data: a}})
	if len(got.Data) != 120 {
		t.Fatalf("broadcast to %v", got.Shape)
	}
	for i0 := range 2 {
		for i1 := range 3 {
			for i2 := range 4 {
				for i3 := range 5 {
					if g, w := got.Data[((i0*3+i1)*4+i2)*5+i3], a[i0*4+i2]*b[i1*5+i3]; g != w {
						t.Fatalf("broadcast [%d %d %d %d] = %v, want %v", i0, i1, i2, i3, g, w)
					}
				}
			}
		}
	}
	got = run1(t, node{op: "GlobalAveragePool", in: []string{"x"}, out: []string{"y"}}, nil, map[string]*Tensor{"x": {Shape: shape, Data: x}})
	for i := range 6 {
		var s float64
		for _, v := range x[i*20 : (i+1)*20] {
			s += float64(v)
		}
		want[i] = float32(s / 20)
	}
	near(t, "pool", got.Data, want[:6], 1e-6)
	if got.Shape[2] != 1 || got.Shape[3] != 1 {
		t.Errorf("pooled to %v", got.Shape)
	}
	for _, v := range []float32{-80, -20, -1, -1e-3, 0, 0.5, 3, 30, 85} {
		e := exp32(v)
		if w := math.Exp(float64(v)); math.Abs(float64(e)-w) > 3e-7*w {
			t.Errorf("exp32(%v) = %v, want %v", v, e, w)
		}
	}
	// Beyond, it saturates: a sigmoid there is 0 or 1 all the same.
	if e := exp32(-100); e != 0 {
		t.Errorf("exp32(-100) = %v", e)
	}
	if e := exp32(100); math.IsInf(float64(e), 0) || e < 1e38 {
		t.Errorf("exp32(100) = %v", e)
	}
}

// A model read from its bytes runs: the swish of a convolution fused, the head's dense layers, and
// only what the outputs asked for need.
func TestParseAndRun(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	w, b := randoms(r, 3*1*3*3), randoms(r, 3)
	dense, bias := randoms(r, 3*2), randoms(r, 2)
	gw, gb := randoms(r, 4*3), randoms(r, 4)
	m, err := ParseModel(onnxModel([][]byte{
		onnxNode("Unsqueeze", []string{"in"}, []string{"u"}, map[string]any{"axes": []int64{1}}),
		onnxNode("Conv", []string{"u", "w", "b"}, []string{"c"}, map[string]any{"group": int64(1), "strides": []int64{2, 2}, "pads": []int64{1, 1, 1, 1}, "kernel_shape": []int64{3, 3}}),
		onnxNode("Sigmoid", []string{"c"}, []string{"s"}, nil),
		onnxNode("Mul", []string{"c", "s"}, []string{"sw"}, nil),
		onnxNode("GlobalAveragePool", []string{"sw"}, []string{"p"}, nil),
		onnxNode("Flatten", []string{"p"}, []string{"f"}, map[string]any{"axis": int64(1)}),
		onnxNode("Gemm", []string{"f", "gw", "gb"}, []string{"g"}, map[string]any{"transB": int64(1), "alpha": float32(1), "beta": float32(1)}),
		onnxNode("Identity", []string{"f"}, []string{"emb"}, nil),
		onnxNode("MatMul", []string{"f", "dense"}, []string{"mm"}, nil),
		onnxNode("Add", []string{"mm", "bias"}, []string{"logits"}, nil),
		onnxNode("Relu", []string{"logits"}, []string{"r"}, nil),
		onnxNode("Softmax", []string{"r"}, []string{"prob"}, map[string]any{"axis": int64(-1)}),
	}, []onnxConst{{"w", []int{3, 1, 3, 3}, w}, {"b", []int{3}, b}, {"dense", []int{3, 2}, dense}, {"bias", []int{2}, bias},
		{"gw", []int{4, 3}, gw}, {"gb", []int{4}, gb}}, []string{"in"}, []string{"g", "emb", "prob"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.nodes {
		if n.op == "Sigmoid" {
			t.Error("the swish was not fused")
		}
	}
	x := randoms(r, 6*5)
	s, err := m.NewSession("emb", "prob")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time from buffers let go of the first
		out, err := s.Run(map[string]*Tensor{"in": {Shape: []int{1, 6, 5}, Data: x}})
		if err != nil {
			t.Fatal(err)
		}
		conv := naiveConv(x, 1, 1, 6, 5, w, 3, 3, 3, b, 1, 2, 2, 1, 1, 1, 1)
		emb := make([]float32, 3)
		for c := range 3 {
			var sum float64
			for _, v := range conv[c*9 : (c+1)*9] {
				sum += float64(v) / (1 + math.Exp(-float64(v)))
			}
			emb[c] = float32(sum / 9)
		}
		near(t, "embedding", out["emb"].Data, emb, 1e-5)
		var lg [2]float64
		for j := range 2 {
			lg[j] = float64(bias[j])
			for k := range 3 {
				lg[j] += float64(emb[k]) * float64(dense[k*2+j])
			}
			lg[j] = max(lg[j], 0)
		}
		e0, e1 := math.Exp(lg[0]), math.Exp(lg[1])
		near(t, "probability", out["prob"].Data, []float32{float32(e0 / (e0 + e1)), float32(e1 / (e0 + e1))}, 1e-5)
		if _, ok := out["g"]; ok {
			t.Error("an output not asked for was given")
		}
	}
	if _, err := m.NewSession("nothing"); err == nil {
		t.Error("an output the model does not have was accepted")
	}
	if _, err := ParseModel([]byte{0x3a, 0x05, 1}); err == nil {
		t.Error("a cut model was read")
	}
	bad := onnxModel([][]byte{onnxNode("LSTM", []string{"in"}, []string{"o"}, nil)}, nil, []string{"in"}, []string{"o"})
	if m, err := ParseModel(bad); err != nil {
		t.Fatal(err)
	} else if _, err := m.NewSession(); err == nil {
		t.Error("an operator not supported was accepted")
	}
}

// The mel bands of a pure tone peak at its frequency.
func TestFrontTone(t *testing.T) {
	f := newMelFront()
	x := make([]float32, frameSize)
	out := make([]float32, melBands)
	for _, hz := range []float64{200, 1000, 4000} {
		for i := range x {
			x[i] = float32(0.5 * math.Sin(2*math.Pi*hz*float64(i)/SampleRate))
		}
		f.frame(x, out)
		top := 0
		for i, v := range out {
			if v > out[top] {
				top = i
			}
		}
		b := f.bands[top]
		lo, hi := float64(b.from)*SampleRate/frameSize, float64(b.from+len(b.w))*SampleRate/frameSize
		if hz < lo || hz > hi {
			t.Errorf("%v Hz peaks in band %d (%v to %v Hz)", hz, top, lo, hi)
		}
	}
}

// The frames are cut as Essentia cuts them: Discogs-EffNet's from the first sample, whole ones only;
// YAMNet's centred on the first sample, up to the first centred from the end on. Patches 93 frames
// apart share their frames, past what is let go of the samples.
func TestCutter(t *testing.T) {
	for _, n := range []int{400, 401, 560, 16000, 16001, 16199, 100000} {
		frames := func(f *melFront, hop int, centred bool) (k int, first []float32) {
			c := &cutter{f: f, hop: hop, patch: 1 << 20, every: 1 << 20, centred: centred, put: func([]float32) bool { return true }}
			x := make([]float32, n)
			for i := range x {
				x[i] = 1
			}
			c.add(x)
			c.end()
			return c.k, c.cur
		}
		if k, _ := frames(newYamFront(), yamHop, true); k != (n+yamHop-1)/yamHop+1 {
			t.Errorf("%d samples: %d YAMNet frames", n, k)
		}
		want := 0
		if n >= frameSize {
			want = (n-frameSize)/hopSize + 1
		}
		if k, _ := frames(newMelFront(), hopSize, false); k != want {
			t.Errorf("%d samples: %d Discogs-EffNet frames", n, k)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	x := randoms(r, 200000) // past 65536 samples, some let go of
	var patches [][]float32
	c := &cutter{f: newYamFront(), hop: yamHop, patch: YamPatch, every: YamPatchHop, centred: true,
		put: func(p []float32) bool { patches = append(patches, p); return true }}
	for i := 0; i < len(x); i += 7000 { // as reads come
		c.add(x[i:min(i+7000, len(x))])
	}
	c.end()
	if want := ((len(x)+yamHop-1)/yamHop+1-YamPatch)/YamPatchHop + 1; len(patches) != want {
		t.Fatalf("%d patches, want %d", len(patches), want)
	}
	shared := (YamPatch - YamPatchHop) * yamBands
	for i := 1; i < len(patches); i++ {
		a, b := patches[i-1][len(patches[i-1])-shared:], patches[i][:shared]
		if d, at := maxDiffs(a, b); d != 0 {
			t.Fatalf("patch %d: frame differs from the patch before by %v at %d", i, d, at)
		}
	}
	if q := quantile([]float32{0.5, 0.1, 0.9, 0.3, 0.7}, 0.9); math.Abs(q-0.82) > 1e-6 { // numpy: 0.82
		t.Errorf("quantile %v", q)
	}
}

func maxDiffs(a, b []float32) (d float64, at int) {
	for i := range a {
		if x := math.Abs(float64(a[i] - b[i])); x > d {
			d, at = x, i
		}
	}
	return d, at
}

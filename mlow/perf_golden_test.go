package mlow

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// perfGoldenFrames is a deterministic mix of speech-like tones, noise,
// silence and full-scale bursts, 60 ms each.
func perfGoldenFrames() [][]float32 {
	rng := rand.New(rand.NewPCG(20261214, 60))
	var frames [][]float32
	t := 0
	for i := 0; i < 240; i++ {
		f := make([]float32, opusFrameSamps)
		for j := range f {
			x := float64(t) / 16000
			switch (i / 20) % 6 {
			case 0: // voiced, slowly gliding pitch
				f0 := 110 + 60*math.Sin(2*math.Pi*0.7*x)
				f[j] = float32(0.4*math.Sin(2*math.Pi*f0*x)*(0.6+0.4*math.Sin(2*math.Pi*4*x)) + 0.15*math.Sin(2*math.Pi*3*f0*x))
			case 1: // noise
				f[j] = float32(0.3 * (rng.Float64()*2 - 1))
			case 2: // silence
				f[j] = 0
			case 3: // full-scale square bursts
				if (t/40)%2 == 0 {
					f[j] = 1
				} else {
					f[j] = -1
				}
			case 4: // low-level noise
				f[j] = float32(0.003 * (rng.Float64()*2 - 1))
			default: // mixed tones + noise
				f[j] = float32(0.3*math.Sin(2*math.Pi*220*x) + 0.1*math.Sin(2*math.Pi*1800*x) + 0.05*(rng.Float64()*2-1))
			}
			t++
		}
		frames = append(frames, f)
	}
	return frames
}

// TestPerfGolden pins the encoder bitstream and decoder output, so
// performance work cannot change a single bit. MLOW_GOLDEN_UPDATE=1 rewrites
// the reference.
func TestPerfGolden(t *testing.T) {
	enc := NewMlowEncoder()
	dec := NewMlowDecoder()
	he, hd := sha256.New(), sha256.New()
	var buf [4]byte
	for i, f := range perfGoldenFrames() {
		pkt, err := enc.Encode(f)
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		binary.LittleEndian.PutUint32(buf[:], uint32(len(pkt)))
		he.Write(buf[:])
		he.Write(pkt)
		for _, v := range dec.Decode(pkt) {
			binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
			hd.Write(buf[:])
		}
	}
	got := "encode " + hex.EncodeToString(he.Sum(nil)) + "\ndecode " + hex.EncodeToString(hd.Sum(nil)) + "\n"
	const path = "testdata/perf_golden.txt"
	if os.Getenv("MLOW_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
		t.Fatalf("bitstream changed:\ngot:\n%swant:\n%s", got, want)
	}
}

// TestPerfGoldenParallel runs several encoders at once, as concurrent calls
// do, so the shared twiddle cache and buffer pool are exercised under -race.
func TestPerfGoldenParallel(t *testing.T) {
	frames := perfGoldenFrames()
	run := func() string {
		enc, dec := NewMlowEncoder(), NewMlowDecoder()
		h := sha256.New()
		var buf [4]byte
		for _, f := range frames {
			pkt, err := enc.Encode(f)
			if err != nil {
				return err.Error()
			}
			h.Write(pkt)
			for _, v := range dec.Decode(pkt) {
				binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
				h.Write(buf[:])
			}
		}
		return hex.EncodeToString(h.Sum(nil))
	}
	want := run()
	got := make(chan string, 4)
	for range 4 {
		go func() { got <- run() }()
	}
	for range 4 {
		if g := <-got; g != want {
			t.Fatalf("parallel encode diverged: %s != %s", g, want)
		}
	}
}

func BenchmarkEncodeFrame(b *testing.B) {
	frames := perfGoldenFrames()
	enc := NewMlowEncoder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := enc.Encode(frames[i%len(frames)]); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeFrame(b *testing.B) {
	frames := perfGoldenFrames()
	enc := NewMlowEncoder()
	var pkts [][]byte
	for _, f := range frames {
		p, err := enc.Encode(f)
		if err != nil {
			b.Fatal(err)
		}
		pkts = append(pkts, p)
	}
	dec := NewMlowDecoder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec.Decode(pkts[i%len(pkts)])
	}
}

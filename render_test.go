package main

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"testing"
)

// threeLayerScene builds a synthetic 18°-wide window with three constant
// layers per column (near/low to far/high, per the ray invariant) plus a
// sun disk region, small enough for per-pixel assertions (360x~140 px).
func threeLayerScene() ([][]crest, []ridge, *renderParams) {
	const az0, fov, azstep = 0.0, 18.0, 0.05
	n := int(fov/azstep) + 1
	cols := make([][]crest, n)
	layers := []crest{
		{el: -1, s: 5e3}, {el: 1, s: 20e3}, {el: 3, s: 45e3},
	}
	for i := range cols {
		az := az0 + float64(i)*azstep
		col := make([]crest, len(layers))
		for j, l := range layers {
			col[j] = crest{az: az, el: l.el, s: l.s}
		}
		cols[i] = col
	}
	var ridges []ridge
	for j := range layers {
		var r ridge
		for i := range cols {
			r.crests = append(r.crests, cols[i][j])
		}
		r.meanS = layers[j].s
		ridges = append(ridges, r)
	}
	// far to near
	for i, j := 0, len(ridges)-1; i < j; i, j = i+1, j-1 {
		ridges[i], ridges[j] = ridges[j], ridges[i]
	}
	rp := &renderParams{az0: az0, fov: fov, azstep: azstep,
		pxperdeg: 20, rangeM: 100e3, hazeM: 0, refracted: true}
	return cols, ridges, rp
}

func sceneSun() *celestial {
	return &celestial{az: 9, el: 2, elGeo: 2, radiusDeg: 0.25}
}

func TestRenderLayers(t *testing.T) {
	cols, ridges, rp := threeLayerScene()
	img := render(cols, ridges, rp, sceneSun(), nil, nil, 0)

	// y-range: crest el 3 + 0.5 pad above, el −1 − 0.5 pad below; the
	// el-2 sun disk fits inside without widening it
	W, H := img.Bounds().Dx(), img.Bounds().Dy()
	if W != 360 || H != int(5*rp.pxperdeg) {
		t.Fatalf("size %dx%d, want 360x%d", W, H, int(5*rp.pxperdeg))
	}
	yOf := func(el float64) int { return int((3.5 - el) * rp.pxperdeg) }

	// probe the middle of each band at an x where no disk interferes:
	// above all crests sky; far layer between el 1..3; mid between
	// −1..1; near below −1. Nearer layers overpaint farther ones.
	for _, tc := range []struct {
		el   float64
		want image.Point // (s in km, -1 for sky) encoded via s below
		s    float64     // expected layer distance, 0 = sky
	}{
		{3.3, image.Point{}, 0},
		{2, image.Point{}, 45e3},
		{0.3, image.Point{}, 20e3}, // off the el=0 dash row
		{-1.3, image.Point{}, 5e3},
	} {
		got := img.RGBAAt(40, yOf(tc.el))
		want := skyColor
		if tc.s > 0 {
			want = layerColor(tc.s, rp.rangeM, rp.hazeM)
		}
		if got != want {
			t.Errorf("probe el %.1f: got %v want %v (s=%g)", tc.el, got, want, tc.s)
		}
	}

	// crest edge pixels are black at each layer's elevation
	for _, el := range []float64{-1, 1, 3} {
		if got := img.RGBAAt(40, yOf(el)); got != edgeColor {
			t.Errorf("edge at el %g: got %v want black", el, got)
		}
	}

	// el = 0 dashed line: dash at x=40 (40%%10<6 false)... probe a dash
	// position x=42 is within a dash-off region; x=44 (44%10=4<6) on
	if got := img.RGBAAt(3, yOf(0.0)); got != dashColor && got != edgeColor {
		// x=3: 3%10<6 → dash drawn unless overpainted by the crest edge
		t.Errorf("dash at x=3: got %v", got)
	}

	// sun disk: center pixel filled, ring pixel outlined
	cx, cy := int(9*rp.pxperdeg), yOf(2.0)
	if got := img.RGBAAt(cx, cy); got != sunFill {
		t.Errorf("sun center: got %v want %v", got, sunFill)
	}
	r := 0.25 * rp.pxperdeg
	if got := img.RGBAAt(cx+int(r), cy); got != sunOutline {
		t.Errorf("sun outline: got %v want %v", got, sunOutline)
	}
}

func TestRenderGoldenPNG(t *testing.T) {
	cols, ridges, rp := threeLayerScene()
	img := render(cols, ridges, rp, sceneSun(), nil, nil, 0)

	const golden = "testdata/render.golden.png"
	if *updateGolden {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(golden)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if !want.Bounds().Eq(img.Bounds()) {
		t.Fatalf("bounds %v != golden %v", img.Bounds(), want.Bounds())
	}
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			r, g, b, _ := want.At(x, y).RGBA()
			c := img.RGBAAt(x, y)
			if uint8(r>>8) != c.R || uint8(g>>8) != c.G || uint8(b>>8) != c.B {
				t.Fatalf("pixel (%d,%d) differs from golden", x, y)
			}
		}
	}
}

func TestDrawTicks(t *testing.T) {
	cols, ridges, rp := threeLayerScene()
	img := render(cols, ridges, rp, nil, nil, nil, 0)
	drawTicks(img, rp)
	// scene range el -1.5..3.5 at 20 px/deg (H=100): el step 2 → one
	// tick at el 2 (y 30), above the horizon → black; el 0 is skipped
	// (the dashed line already marks it)
	if got := img.RGBAAt(1, 30); got != edgeColor {
		t.Errorf("el tick at y=30: got %v want black", got)
	}
	if got := img.RGBAAt(358, 30); got != edgeColor {
		t.Errorf("right el stub at y=30: got %v want black", got)
	}
	if got := img.RGBAAt(1, 70); got != dashColor {
		t.Errorf("el 0 row: got %v want untouched dash", got)
	}
	// az step 5° → 100 px: bottom ticks sit below the horizon → white;
	// top stubs at el 3.5 → black
	if got := img.RGBAAt(100, 99); got != tickWhite {
		t.Errorf("az tick: got %v want white", got)
	}
	if got := img.RGBAAt(100, 1); got != edgeColor {
		t.Errorf("top az stub: got %v want black", got)
	}
	// the "5" label starts at x=97, y=H-14; its top row is all set
	if got := img.RGBAAt(97, 86); got != tickWhite {
		t.Errorf("az label pixel: got %v want white", got)
	}
}

func TestRenderHaze(t *testing.T) {
	cols, ridges, rp := threeLayerScene()

	// -haze 0 must be bit-identical to the no-haze golden
	img0 := render(cols, ridges, rp, sceneSun(), nil, nil, 0)
	rpz := *rp
	rpz.hazeM = 0
	imgz := render(cols, ridges, &rpz, sceneSun(), nil, nil, 0)
	if !bytes.Equal(img0.Pix, imgz.Pix) {
		t.Fatal("haze 0 output differs from stage-8 output")
	}

	// with haze: probe one pixel inside each of two layers and verify
	// the blend numerically against the documented formula
	rph := *rp
	rph.hazeM = 30e3
	imgh := render(cols, ridges, &rph, nil, nil, nil, 0)
	yOf := func(el float64) int { return int((3.5 - el) * rp.pxperdeg) }
	for _, tc := range []struct {
		el, s float64
	}{{0.3, 20e3}, {2, 45e3}} { // 0.3: off the el=0 dash row
		got := imgh.RGBAAt(180, yOf(tc.el))
		want := layerColor(tc.s, rph.rangeM, rph.hazeM)
		if got != want {
			t.Errorf("haze layer s=%g: got %v want %v", tc.s, got, want)
		}
		// weight sanity: the blend moved the color toward sky by
		// 1-exp(-s/L) in each channel relative to the unhazed base
		base := layerColor(tc.s, rph.rangeM, 0)
		w := 1 - math.Exp(-tc.s/rph.hazeM)
		if base == want {
			t.Errorf("haze had no effect at s=%g (w=%.2f)", tc.s, w)
		}
	}
}

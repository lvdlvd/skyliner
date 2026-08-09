package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestResampleBlockMax decimates a synthetic 10x10 tile by 5 and checks
// block-max semantics, nodata handling, and the adjusted georeferencing.
func TestResampleBlockMax(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	const w, h, res = 10, 10, 0.01
	samples := make([]float64, w*h)
	for r := 0; r < h; r++ {
		for c := 0; c < w; c++ {
			samples[r*w+c] = float64(r*w + c)
		}
	}
	samples[7*w+3] = 999     // spike inside block (0,1): the max must survive
	for r := 0; r < 5; r++ { // block (1,0) all nodata
		for c := 5; c < 10; c++ {
			samples[r*w+c] = -9999
		}
	}
	src := filepath.Join(srcDir, "t.tif")
	writeTestTIFF(t, src, w, h, 8.0, 46.1, res, res, "f32", samples, "-9999", false)

	if err := resampleAll([]string{src}, dstDir, 5*res*mPerDegLonEq*math.Cos(46.1*dtr)); err != nil {
		t.Fatal(err)
	}
	tile, lv95, err := readTileHeader(filepath.Join(dstDir, "t.tif"))
	if err != nil {
		t.Fatal(err)
	}
	if lv95 {
		t.Error("geographic tile misdetected after resampling")
	}
	if tile.W != 2 || tile.H != 2 || math.Abs(tile.sx-5*res) > 1e-12 {
		t.Fatalf("resampled geometry: W %d H %d sx %g", tile.W, tile.H, tile.sx)
	}

	// raw raster values (a 2x2 tile has no interior for bilinear probes)
	f, err := os.Open(filepath.Join(dstDir, "t.tif"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ifd, err := OpenTIFF(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadSamples(ifd)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{44, -9999, 999, 99} // row-major; -9999: all-nodata block
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("cell %d: got %g want %g", i, got[i], want[i])
		}
	}
}

package main

import (
	"bytes"
	"flag"
	"os"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

// TestPrintRidgesGolden renders the tables for a deterministic synthetic
// scene (near wall plus flat-plane skyline) against testdata/tables.golden.
func TestPrintRidgesGolden(t *testing.T) {
	R := gaussianRadius(obsLat)
	// elevated observer: the wall crest sits below the horizon, so both
	// the far skyline and the near wall are visible — two tables, far
	// first
	dem := wallSampler(R, []struct{ from, to, h float64 }{{4.8e3, 5.2e3, 300}})
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: 500,
		dir: 45, fov: 0.4, azstep: 0.1, rangeM: 100e3, minStep: 30}
	var buf bytes.Buffer
	printRidges(&buf, horizon(dem, p))

	const golden = "testdata/tables.golden"
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("output differs from %s:\ngot:\n%swant:\n%s", golden, buf.Bytes(), want)
	}
}

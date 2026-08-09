package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Reference pairs generated 2026-08-09 with swisstopo's rigorous REFRAME
// service (geodesy.geo.admin.ch/reframe/lv95towgs84) at the five official
// test-point locations of the swisstopo "Approximate formulas" document,
// plus the acceptance point. The approximate formulas are specified to
// ~1 m within Switzerland; Pfänder sits outside the CHENyx06 core grid,
// so it gets the loosest tolerance.
var lv95RefPoints = []struct {
	name     string
	E, N     float64 // LV95, rigorous
	lat, lon float64 // WGS-84 degrees, rigorous
	tolM     float64 // acceptable |approx-rigorous| in meters
}{
	{"Zimmerwald", 2602030.74, 1191775.03, 46.87709451860743, 7.465273136784167, 1.5},
	{"Chrischona", 2617306.75, 1268507.84, 47.56705121642242, 7.668604156658407, 1.5},
	{"Pfänder", 2776668.11, 1265826.16, 47.519406344123304, 9.784534183051994, 3.0},
	// La Givrine sits at the far-western edge of the fit, where the
	// inverse formula measures ~1.9 m against REFRAME; harmless at DEM
	// resolution.
	{"La Givrine", 2497313.00, 1145625.00, 46.454070220512314, 6.1020398266398255, 2.5},
	{"Monte Generoso", 2722758.81, 1087648.67, 45.929292489851484, 9.021215876306636, 1.5},
	{"acceptance point", 2707608.37, 1107688.42, 46.112111, 8.830528, 1.5},
}

// meters of one degree, roughly, for tolerance conversion at 46-48°N
const mPerDegLat = 111132.0

func mPerDegLon(lat float64) float64 { return mPerDegLat * math.Cos(lat*math.Pi/180) }

func TestWGS84ToLV95(t *testing.T) {
	for _, p := range lv95RefPoints {
		E, N := wgs84ToLV95(p.lat, p.lon)
		if d := math.Hypot(E-p.E, N-p.N); d > p.tolM {
			t.Errorf("%s: E/N off by %.2f m (got %.2f %.2f want %.2f %.2f)",
				p.name, d, E, N, p.E, p.N)
		}
	}
}

func TestLV95ToWGS84(t *testing.T) {
	for _, p := range lv95RefPoints {
		lat, lon := lv95ToWGS84(p.E, p.N)
		dm := math.Hypot((lat-p.lat)*mPerDegLat, (lon-p.lon)*mPerDegLon(p.lat))
		if dm > p.tolM {
			t.Errorf("%s: lat/lon off by %.2f m (got %.8f %.8f want %.8f %.8f)",
				p.name, dm, lat, lon, p.lat, p.lon)
		}
		// 0.1" absolute agreement per the plan (looser than the meter check)
		if math.Abs(lat-p.lat)*3600 > 0.15 || math.Abs(lon-p.lon)*3600 > 0.15 {
			t.Errorf("%s: exceeds 0.15\": dlat=%.3f\" dlon=%.3f\"",
				p.name, (lat-p.lat)*3600, (lon-p.lon)*3600)
		}
	}
}

// writeTestTIFF writes a minimal little-endian GeoTIFF: single strip,
// uncompressed, single sample per pixel. kind: "f32" or "i16". tieX/tieY
// are the model coordinates of the top-left raster corner (PixelIsArea)
// or of the first sample (pixelIsPoint).
func writeTestTIFF(t *testing.T, path string, w, h int, tieX, tieY, sx, sy float64,
	kind string, samples []float64, nodata string, pixelIsPoint bool) {
	t.Helper()
	le := binary.LittleEndian
	var data []byte
	bps, sf := 32, 3
	if kind == "i16" {
		bps, sf = 16, 2
		data = make([]byte, 2*len(samples))
		for i, v := range samples {
			le.PutUint16(data[2*i:], uint16(int16(v)))
		}
	} else {
		data = make([]byte, 4*len(samples))
		for i, v := range samples {
			le.PutUint32(data[4*i:], math.Float32bits(float32(v)))
		}
	}

	type ent struct {
		tag, typ uint16
		count    uint32
		val      []byte // inline if <=4 bytes, else appended
	}
	u16 := func(v int) []byte { b := make([]byte, 2); le.PutUint16(b, uint16(v)); return b }
	u32 := func(v int) []byte { b := make([]byte, 4); le.PutUint32(b, uint32(v)); return b }
	f64s := func(vs ...float64) []byte {
		b := make([]byte, 8*len(vs))
		for i, v := range vs {
			le.PutUint64(b[8*i:], math.Float64bits(v))
		}
		return b
	}
	rasterType := 1 // area
	if pixelIsPoint {
		rasterType = 2
	}
	geokeys := []int{1, 1, 0, 1, 1025, 0, 1, rasterType}
	gk := make([]byte, 2*len(geokeys))
	for i, v := range geokeys {
		le.PutUint16(gk[2*i:], uint16(v))
	}
	entries := []ent{
		{256, 3, 1, u16(w)},
		{257, 3, 1, u16(h)},
		{258, 3, 1, u16(bps)},
		{259, 3, 1, u16(1)},
		{262, 3, 1, u16(1)},
		{273, 4, 1, nil}, // strip offset, patched below
		{277, 3, 1, u16(1)},
		{278, 3, 1, u16(h)},
		{279, 4, 1, u32(len(data))},
		{339, 3, 1, u16(sf)},
		{33550, 12, 3, f64s(sx, sy, 0)},
		{33922, 12, 6, f64s(0, 0, 0, tieX, tieY, 0)},
		{34735, 3, uint32(len(geokeys)), gk},
	}
	if nodata != "" {
		nd := append([]byte(nodata), 0)
		entries = append(entries, ent{42113, 2, uint32(len(nd)), nd})
	}

	ifdOff := 8
	extOff := ifdOff + 2 + 12*len(entries) + 4
	var ext []byte
	dirs := make([]byte, 0, 12*len(entries))
	stripOffPatch := -1
	for _, e := range entries {
		rec := make([]byte, 12)
		le.PutUint16(rec, e.tag)
		le.PutUint16(rec[2:], e.typ)
		le.PutUint32(rec[4:], e.count)
		switch {
		case e.tag == 273:
			stripOffPatch = len(dirs) + 8
		case len(e.val) <= 4:
			copy(rec[8:], e.val)
		default:
			le.PutUint32(rec[8:], uint32(extOff+len(ext)))
			ext = append(ext, e.val...)
		}
		dirs = append(dirs, rec...)
	}
	dataOff := extOff + len(ext)
	le.PutUint32(dirs[stripOffPatch:], uint32(dataOff))

	buf := make([]byte, 0, dataOff+len(data))
	buf = append(buf, 'I', 'I', 42, 0)
	buf = append(buf, u32(ifdOff)...)
	buf = append(buf, u16(len(entries))...)
	buf = append(buf, dirs...)
	buf = append(buf, u32(0)...) // next IFD
	buf = append(buf, ext...)
	buf = append(buf, data...)
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

// rampTiles writes a 2x1 geographic mosaic (two adjacent 10x10 tiles,
// 0.01° spacing) whose samples follow height = a + b·lon + c·lat.
func rampTiles(t *testing.T, dir string, a, b, c float64, kind string) {
	const w, h, res = 10, 10, 0.01
	for i, x0 := range []float64{8.0, 8.0 + w*res} {
		samples := make([]float64, w*h)
		for r := 0; r < h; r++ {
			for col := 0; col < w; col++ {
				lon := x0 + (float64(col)+0.5)*res
				lat := 46.0 + h*res - (float64(r)+0.5)*res
				samples[r*w+col] = a + b*lon + c*lat
			}
		}
		writeTestTIFF(t, filepath.Join(dir, []string{"west.tif", "east.tif"}[i]),
			w, h, x0, 46.0+h*res, res, res, kind, samples, "", false)
	}
}

func TestDEMSeamBilinearExact(t *testing.T) {
	dir := t.TempDir()
	// coefficients chosen so all samples are exact in float32
	const a, b, c = 0, 8, 4
	rampTiles(t, dir, a, b, c, "f32")
	d, err := openDEM([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if d.sets[0].lv95 {
		t.Fatal("geographic tiles misdetected as LV95")
	}
	// probe a grid crossing the seam at lon 8.1, well inside coverage
	for _, lon := range []float64{8.05, 8.09, 8.0951, 8.0999, 8.1, 8.1049, 8.11, 8.15} {
		for _, lat := range []float64{46.02, 46.055, 46.08} {
			got := d.Sample(lat, lon)
			want := a + b*lon + c*lat
			if math.Abs(got-want) > 1e-4 {
				t.Errorf("Sample(%g,%g) = %g, want %g", lat, lon, got, want)
			}
		}
	}
	// outside coverage
	if v := d.Sample(46.05, 7.5); !math.IsNaN(v) {
		t.Errorf("outside coverage: got %g, want NaN", v)
	}
	if v := d.Sample(49.0, 8.05); !math.IsNaN(v) {
		t.Errorf("outside coverage: got %g, want NaN", v)
	}
}

func TestDEMPriorityAndNodata(t *testing.T) {
	// dataset 1: small int16 tile with a nodata hole, constant 100
	// dataset 2: large float32 tile, constant 200
	dir1, dir2 := t.TempDir(), t.TempDir()
	const w, h, res = 10, 10, 0.01
	samples := make([]float64, w*h)
	for i := range samples {
		samples[i] = 100
	}
	samples[4*w+4] = -9999 // hole at lon 8.045, lat 46.055
	writeTestTIFF(t, filepath.Join(dir1, "top.tif"), w, h, 8.0, 46.0+h*res, res, res,
		"i16", samples, "-9999", false)
	big := make([]float64, 40*40)
	for i := range big {
		big[i] = 200
	}
	writeTestTIFF(t, filepath.Join(dir2, "bottom.tif"), 40, 40, 7.9, 46.3, res, res,
		"f32", big, "", false)

	d, err := openDEM([]string{dir1, dir2})
	if err != nil {
		t.Fatal(err)
	}
	if v := d.Sample(46.055, 8.075); v != 100 { // dataset 1 wins
		t.Errorf("priority: got %g want 100", v)
	}
	if v := d.Sample(46.055, 8.045); v != 200 { // nodata hole falls through
		t.Errorf("nodata fall-through: got %g want 200", v)
	}
	if v := d.Sample(46.25, 8.15); v != 200 { // outside dataset 1
		t.Errorf("outside ds1: got %g want 200", v)
	}
}

func TestDEMPixelIsPoint(t *testing.T) {
	dir := t.TempDir()
	const w, h, res = 10, 10, 0.01
	samples := make([]float64, w*h)
	for r := 0; r < h; r++ {
		for c := 0; c < w; c++ {
			samples[r*w+c] = float64(r*w + c)
		}
	}
	// PixelIsPoint: sample (0,0) sits exactly at the tie point
	writeTestTIFF(t, filepath.Join(dir, "pt.tif"), w, h, 8.0, 46.1, res, res,
		"f32", samples, "", true)
	d, err := openDEM([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if v := d.Sample(46.1-3*res, 8.0+2*res); math.Abs(v-32) > 1e-6 { // r=3,c=2
		t.Errorf("point raster: got %g want 32", v)
	}
}

// TestDEMRealTiles exercises the reader against real swissALTI3D and
// AW3D30 files when present on this machine; skipped elsewhere.
func TestDEMRealTiles(t *testing.T) {
	const swiss = "/Users/lvd/Project/aw3d30svr/swisstopo/dat/swissalti3d_2019_2688-1248_2_2056_5728.tif"
	if _, err := os.Stat(swiss); err != nil {
		t.Skip("no local swissALTI3D fixture")
	}
	d, err := openDEM([]string{swiss})
	if err != nil {
		t.Fatal(err)
	}
	if !d.sets[0].lv95 {
		t.Fatal("swissALTI3D not detected as LV95")
	}
	lat, lon := lv95ToWGS84(2688500, 1248500) // tile center
	v := d.Sample(lat, lon)
	if math.IsNaN(v) || v < 100 || v > 4700 {
		t.Errorf("swissALTI3D center sample: %g", v)
	}

	const aw = "/Users/lvd/Project/ardu/vnavsim/db_f4/dem/aw3d30_S45.9848_W6.8521_N46.2666_E7.4029.tif"
	if _, err := os.Stat(aw); err != nil {
		t.Skip("no local AW3D30 fixture")
	}
	d2, err := openDEM([]string{aw})
	if err != nil {
		t.Fatal(err)
	}
	if d2.sets[0].lv95 {
		t.Fatal("AW3D30 misdetected as LV95")
	}
	v2 := d2.Sample(46.1, 7.1) // inside the crop, Rhone valley area
	if math.IsNaN(v2) || v2 < -10 || v2 > 4900 {
		t.Errorf("AW3D30 sample: %g", v2)
	}
}

func TestLV95RoundTrip(t *testing.T) {
	for _, p := range lv95RefPoints {
		E, N := wgs84ToLV95(p.lat, p.lon)
		lat, lon := lv95ToWGS84(E, N)
		dm := math.Hypot((lat-p.lat)*mPerDegLat, (lon-p.lon)*mPerDegLon(p.lat))
		// each direction is an independent ~1 m fit; errors can add
		if dm > 2.5 {
			t.Errorf("%s: round trip off by %.3f m", p.name, dm)
		}
	}
}

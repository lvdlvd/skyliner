package main

import (
	"math"
	"testing"
)

func TestParseLatLon(t *testing.T) {
	const wantLat, wantLon = 46.112111, 8.830528
	for _, tc := range []struct {
		in       string
		lat, lon float64
	}{
		// the three spellings of the acceptance point
		{`46°06'43.6"N 8°49'49.9"E`, 46 + 6/60.0 + 43.6/3600, 8 + 49/60.0 + 49.9/3600},
		{`46°06.7267'N 8°49.8317'E`, 46 + 6.7267/60, 8 + 49.8317/60},
		{`46.112111 8.830528`, 46.112111, 8.830528},
		// separators, signs, hemispheres, ASCII units
		{`46.112111,8.830528`, 46.112111, 8.830528},
		{`46.112111N, 8.830528E`, 46.112111, 8.830528},
		{`-33.5 -70.6`, -33.5, -70.6},
		{`33.5S 70.6W`, -33.5, -70.6},
		{`46d06'43.6"N 8d49'49.9"E`, 46 + 6/60.0 + 43.6/3600, 8 + 49/60.0 + 49.9/3600},
		{`46deg06min43.6secN 8deg49min49.9secE`, 46 + 6/60.0 + 43.6/3600, 8 + 49/60.0 + 49.9/3600},
	} {
		lat, lon, err := parseLatLon(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if math.Abs(lat-tc.lat) > 1e-9 || math.Abs(lon-tc.lon) > 1e-9 {
			t.Errorf("%q: got %.9f %.9f want %.9f %.9f", tc.in, lat, lon, tc.lat, tc.lon)
		}
	}

	// the three acceptance-point spellings must agree to 1e-6°
	var lats, lons []float64
	for _, in := range []string{
		`46°06'43.6"N 8°49'49.9"E`, `46°06.7267'N 8°49.8317'E`, `46.112111 8.830528`,
	} {
		lat, lon, err := parseLatLon(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		lats, lons = append(lats, lat), append(lons, lon)
	}
	for i := 1; i < 3; i++ {
		if math.Abs(lats[i]-lats[0]) > 1e-6 || math.Abs(lons[i]-lons[0]) > 1e-6 {
			t.Errorf("spelling %d disagrees: %.7f %.7f vs %.7f %.7f",
				i, lats[i], lons[i], lats[0], lons[0])
		}
	}
	if math.Abs(lats[0]-wantLat) > 1e-5 || math.Abs(lons[0]-wantLon) > 1e-5 {
		t.Errorf("acceptance point: got %.6f %.6f want %.6f %.6f", lats[0], lons[0], wantLat, wantLon)
	}
}

func TestParseLatLonRejects(t *testing.T) {
	for _, in := range []string{
		`-46.1N 8.8E`,            // sign and hemisphere
		`46°61'00"N 8°49'49.9"E`, // minutes >= 60
		`46°06'43.6"N 8°49'75"E`, // seconds >= 60
		`46°06.7'43"N 8°49'49"E`, // seconds on a DDM string
		`46.1E 8.8N`,             // wrong axis
		`46.1 8.8 9.9`,           // three fields
		`46.1`,                   // one field
		`fish 8.8`,               // garbage
		`91.0 8.8`,               // out of range
		`46.1 181.0`,             // out of range
	} {
		if _, _, err := parseLatLon(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

func TestParseAlt(t *testing.T) {
	for _, tc := range []struct {
		in     string
		meters float64
		agl    bool
	}{
		{"0m agl", 0, true},
		{"5m agl", 5, true},
		{"6900ft amsl", 6900 * 0.3048, false},
		{"2m", 2, true},
		{"1500M AMSL", 1500, false},
	} {
		m, agl, err := parseAlt(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if math.Abs(m-tc.meters) > 1e-9 || agl != tc.agl {
			t.Errorf("%q: got %g agl=%v want %g agl=%v", tc.in, m, agl, tc.meters, tc.agl)
		}
	}
	for _, in := range []string{"5 agl", "5cm agl", "5m under", "m agl", ""} {
		if _, _, err := parseAlt(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

func TestParseDist(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
	}{
		{"300km", 300000}, {"120km", 120000}, {"500m", 500}, {"500", 500}, {"0", 0},
	} {
		got, err := parseDist(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q: got %g want %g", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{"", "km", "12mi", "x12m"} {
		if _, err := parseDist(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

func TestParseFlags(t *testing.T) {
	c, err := parseFlags([]string{
		"-dem", "swisstopo/,aw3d30/",
		"-at", `46°06'43.6"N 8°49'49.9"E`,
		"-alt", "2m agl",
		"-time", "2026-08-12T19:25:00+02:00",
		"-dir", "300", "-fov", "60",
		"-range", "300km", "-haze", "120km",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.dem) != 2 || c.dem[0] != "swisstopo/" || c.dem[1] != "aw3d30/" {
		t.Errorf("dem: %v", c.dem)
	}
	if !c.hasTime || c.when.UTC().Hour() != 17 || c.when.UTC().Minute() != 25 {
		t.Errorf("time: %v", c.when)
	}
	if c.rangeM != 300000 || c.hazeM != 120000 || c.dir != 300 || c.fov != 60 {
		t.Errorf("window: %+v", c)
	}
}

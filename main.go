// Skyline computes the terrain silhouette panorama — every visible ridge
// line in topocentric azimuth/elevation — for a vantage point over a set
// of DEM GeoTIFF tiles (swisstopo swissALTI3D and/or JAXA AW3D30), with
// earth curvature and refraction. Optionally places sun and moon and
// renders a PNG. See README.md.
package main

import (
	"flag"
	"fmt"
	"image/png"
	"io"
	"log"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type config struct {
	dem        []string  // dataset dirs/files, priority order
	lat, lon   float64   // vantage, WGS-84 degrees
	altM       float64   // observer altitude value, meters
	altAGL     bool      // true: altM is above DEM surface; false: AMSL
	when       time.Time // zero: no ephemeris
	hasTime    bool
	dir, fov   float64 // window center and full width, degrees
	rangeM     float64 // max ray distance, meters
	azstep     float64 // azimuth sampling, degrees
	refraction float64 // refraction coefficient k
	hazeM      float64 // haze characteristic length, meters (0=off)
	peaks      string  // TSV path
	png        string  // output image path
	pxperdeg   float64
	maxlabels  int
	resampleM  float64 // target grid spacing for -resample mode (0=off)
	out        string  // destination directory for -resample
	noticks    bool    // suppress the tick frame in PNG output
}

func parseFlags(args []string) (*config, error) {
	c := &config{}
	fs := flag.NewFlagSet("skyliner", flag.ContinueOnError)
	demFlag := fs.String("dem", "", "comma-separated DEM directories or files, priority order")
	atFlag := fs.String("at", "", "vantage point: lat lon (DD, DDM or DMS)")
	altFlag := fs.String("alt", "0m agl", "observer altitude, e.g. '5m agl', '6900ft amsl'")
	timeFlag := fs.String("time", "", "RFC 3339 date/time for sun and moon (optional)")
	fs.Float64Var(&c.dir, "dir", 0, "window center azimuth, degrees true")
	fs.Float64Var(&c.fov, "fov", 360, "window full width, degrees")
	rangeFlag := fs.String("range", "300km", "maximum ray distance (m or km suffix)")
	fs.Float64Var(&c.azstep, "azstep", 0.05, "azimuth sampling step, degrees")
	fs.Float64Var(&c.refraction, "refraction", 0.13, "refraction coefficient k (0 to disable)")
	hazeFlag := fs.String("haze", "0", "haze characteristic length (m or km suffix, 0=off)")
	fs.StringVar(&c.peaks, "peaks", "", "peak names TSV (name lat lon elev_m)")
	fs.StringVar(&c.png, "png", "", "output PNG path (default: tables to stdout)")
	fs.Float64Var(&c.pxperdeg, "pxperdeg", 20, "PNG pixels per degree")
	fs.IntVar(&c.maxlabels, "maxlabels", 12, "max peak labels per 60 degrees of window")
	resampleFlag := fs.String("resample", "", "decimate -dem tiles to this grid spacing (block max) into -out and exit")
	fs.StringVar(&c.out, "out", "", "destination directory for -resample")
	fs.BoolVar(&c.noticks, "noticks", false, "suppress azimuth/elevation ticks in PNG output")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	if *demFlag != "" {
		for _, d := range strings.Split(*demFlag, ",") {
			if d = strings.TrimSpace(d); d != "" {
				c.dem = append(c.dem, d)
			}
		}
	}
	var err error
	if *resampleFlag != "" {
		if c.resampleM, err = parseDist(*resampleFlag); err != nil {
			return nil, fmt.Errorf("-resample: %w", err)
		}
		if c.resampleM <= 0 || len(c.dem) == 0 || c.out == "" {
			return nil, fmt.Errorf("-resample needs a positive spacing, -dem and -out")
		}
		return c, nil // resample mode: no vantage point needed
	}
	if *atFlag == "" {
		return nil, fmt.Errorf("-at is required")
	}
	if c.lat, c.lon, err = parseLatLon(*atFlag); err != nil {
		return nil, fmt.Errorf("-at: %w", err)
	}
	if c.altM, c.altAGL, err = parseAlt(*altFlag); err != nil {
		return nil, fmt.Errorf("-alt: %w", err)
	}
	if *timeFlag != "" {
		if c.when, err = time.Parse(time.RFC3339, *timeFlag); err != nil {
			return nil, fmt.Errorf("-time: %w", err)
		}
		c.hasTime = true
	}
	if c.rangeM, err = parseDist(*rangeFlag); err != nil {
		return nil, fmt.Errorf("-range: %w", err)
	}
	if c.hazeM, err = parseDist(*hazeFlag); err != nil {
		return nil, fmt.Errorf("-haze: %w", err)
	}
	if c.fov <= 0 || c.fov > 360 {
		return nil, fmt.Errorf("-fov: %g out of range (0,360]", c.fov)
	}
	if c.azstep <= 0 {
		return nil, fmt.Errorf("-azstep: must be positive")
	}
	if c.rangeM <= 0 {
		return nil, fmt.Errorf("-range: must be positive")
	}
	return c, nil
}

// parseLatLon accepts "lat lon" (comma or whitespace separated), each in
// decimal degrees, degrees decimal minutes, or degrees minutes decimal
// seconds, with °'" or the ASCII substitutes d/deg, min, sec, and either
// a leading sign or a trailing hemisphere letter.
func parseLatLon(s string) (lat, lon float64, err error) {
	parts := strings.Fields(strings.ReplaceAll(s, ",", " "))
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("want two coordinates, got %d in %q", len(parts), s)
	}
	lat, err = parseAngle(parts[0], "NS")
	if err != nil {
		return 0, 0, fmt.Errorf("latitude %q: %w", parts[0], err)
	}
	lon, err = parseAngle(parts[1], "EW")
	if err != nil {
		return 0, 0, fmt.Errorf("longitude %q: %w", parts[1], err)
	}
	if math.Abs(lat) > 90 {
		return 0, 0, fmt.Errorf("latitude %g out of range", lat)
	}
	if math.Abs(lon) > 180 {
		return 0, 0, fmt.Errorf("longitude %g out of range", lon)
	}
	return lat, lon, nil
}

// angleRe matches D[.D] | D°M[.M]' | D°M'S[.S]" after unit normalization.
var angleRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)(?:°(?:(\d+(?:\.\d+)?)(?:'(?:(\d+(?:\.\d+)?)")?)?)?)?$`)

func parseAngle(tok, hemis string) (float64, error) {
	neg := false
	signed := false
	// trailing hemisphere letter
	if n := len(tok); n > 0 {
		switch last := tok[n-1]; {
		case strings.ContainsRune(hemis, rune(last)) || strings.ContainsRune(strings.ToLower(hemis), rune(last)):
			neg = last == hemis[1] || last == strings.ToLower(hemis)[1]
			tok = tok[:n-1]
			signed = true
		case last == 'N' || last == 'S' || last == 'E' || last == 'W' ||
			last == 'n' || last == 's' || last == 'e' || last == 'w':
			return 0, fmt.Errorf("hemisphere %c not valid on this axis", last)
		}
	}
	if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+") {
		if signed {
			return 0, fmt.Errorf("both sign and hemisphere letter")
		}
		neg = tok[0] == '-'
		tok = tok[1:]
	}
	// normalize unit spellings to °'"
	r := strings.NewReplacer("deg", "°", "min", "'", "sec", "\"", "d", "°", "″", "\"", "′", "'")
	tok = r.Replace(tok)
	m := angleRe.FindStringSubmatch(tok)
	if m == nil {
		return 0, fmt.Errorf("cannot parse angle")
	}
	deg, _ := strconv.ParseFloat(m[1], 64)
	val := deg
	if m[2] != "" {
		if strings.Contains(m[1], ".") {
			return 0, fmt.Errorf("fractional degrees with minutes")
		}
		min, _ := strconv.ParseFloat(m[2], 64)
		if min >= 60 {
			return 0, fmt.Errorf("minutes %g >= 60", min)
		}
		val += min / 60
		if m[3] != "" {
			if strings.Contains(m[2], ".") {
				return 0, fmt.Errorf("seconds after fractional minutes")
			}
			sec, _ := strconv.ParseFloat(m[3], 64)
			if sec >= 60 {
				return 0, fmt.Errorf("seconds %g >= 60", sec)
			}
			val += sec / 3600
		}
	}
	if neg {
		val = -val
	}
	return val, nil
}

// parseAlt parses "<number><unit> <ref>": unit m or ft, ref agl or amsl
// (default agl).
func parseAlt(s string) (meters float64, agl bool, err error) {
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) < 1 || len(fields) > 2 {
		return 0, false, fmt.Errorf("want '<number><unit> <agl|amsl>', got %q", s)
	}
	v := fields[0]
	switch {
	case strings.HasSuffix(v, "ft"):
		meters, err = strconv.ParseFloat(v[:len(v)-2], 64)
		meters *= 0.3048
	case strings.HasSuffix(v, "m"):
		meters, err = strconv.ParseFloat(v[:len(v)-1], 64)
	default:
		return 0, false, fmt.Errorf("altitude unit must be m or ft in %q", s)
	}
	if err != nil {
		return 0, false, fmt.Errorf("bad altitude number in %q", s)
	}
	agl = true
	if len(fields) == 2 {
		switch fields[1] {
		case "agl":
		case "amsl":
			agl = false
		default:
			return 0, false, fmt.Errorf("altitude reference must be agl or amsl in %q", s)
		}
	}
	return meters, agl, nil
}

// parseDist parses a distance with optional m or km suffix; bare numbers
// are meters.
func parseDist(s string) (float64, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	mul := 1.0
	switch {
	case strings.HasSuffix(s, "km"):
		mul, s = 1000, s[:len(s)-2]
	case strings.HasSuffix(s, "m"):
		s = s[:len(s)-1]
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, fmt.Errorf("bad distance %q", s)
	}
	return v * mul, nil
}

// A peak is one row of the -peaks TSV: name, WGS-84 degrees, meters.
type peak struct {
	name     string
	lat, lon float64
	elev     float64
}

// loadPeaks reads a TSV of `name TAB lat TAB lon TAB elev_m`. Blank
// lines and #-comments are skipped.
func loadPeaks(path string) ([]peak, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var peaks []peak
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			return nil, fmt.Errorf("%s:%d: want 4 tab-separated fields, got %d", path, i+1, len(f))
		}
		var p peak
		p.name = strings.TrimSpace(f[0])
		if p.lat, err = strconv.ParseFloat(strings.TrimSpace(f[1]), 64); err != nil {
			return nil, fmt.Errorf("%s:%d: bad lat: %v", path, i+1, err)
		}
		if p.lon, err = strconv.ParseFloat(strings.TrimSpace(f[2]), 64); err != nil {
			return nil, fmt.Errorf("%s:%d: bad lon: %v", path, i+1, err)
		}
		if p.elev, err = strconv.ParseFloat(strings.TrimSpace(f[3]), 64); err != nil {
			return nil, fmt.Errorf("%s:%d: bad elev: %v", path, i+1, err)
		}
		peaks = append(peaks, p)
	}
	return peaks, nil
}

// printRidges writes one table per ridge segment, far to near, per
// README Outputs: header with id, mean distance and azimuth span, then
// fixed-width az/el/dist rows.
func printRidges(w io.Writer, ridges []ridge) {
	for i, r := range ridges {
		first, last := r.crests[0], r.crests[len(r.crests)-1]
		fmt.Fprintf(w, "# ridge %d  dist %.1fkm  az %.2f..%.2f\n",
			i+1, r.meanS/1000, first.az, last.az)
		for _, c := range r.crests {
			fmt.Fprintf(w, "%7.2f %7.2f %7.1f\n", c.az, c.el, c.s/1000)
		}
	}
}

// finestRes and coarsestRes return the smallest and largest sample
// spacing of any dataset, in meters, evaluated at latitude lat for
// geographic grids. The finest paces the ray marching; the coarsest
// sets the peak-matching tolerance, since a summit may sit anywhere in
// the mosaic.
func (d *DEM) finestRes(lat float64) float64   { return d.resExtreme(lat, math.Min, math.Inf(1)) }
func (d *DEM) coarsestRes(lat float64) float64 { return d.resExtreme(lat, math.Max, 0) }

func (d *DEM) resExtreme(lat float64, pick func(a, b float64) float64, start float64) float64 {
	res := start
	for _, s := range d.sets {
		for _, t := range s.tiles {
			r := t.sx
			if !s.lv95 {
				r *= mPerDegLonEq * math.Cos(lat*dtr)
			}
			res = pick(res, r)
		}
	}
	return res
}

const mPerDegLonEq = 111320.0

func main() {
	log.SetFlags(0)
	c, err := parseFlags(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	if len(c.dem) == 0 {
		log.Fatal("-dem is required")
	}
	if c.resampleM > 0 {
		if err := resampleAll(c.dem, c.out, c.resampleM); err != nil {
			log.Fatal(err)
		}
		return
	}
	dem, err := openDEM(c.dem)
	if err != nil {
		log.Fatal(err)
	}
	h0 := c.altM
	if c.altAGL {
		ground := dem.Sample(c.lat, c.lon)
		if math.IsNaN(ground) {
			log.Fatalf("no DEM coverage at vantage %.6f %.6f", c.lat, c.lon)
		}
		h0 += ground
	}
	p := &horizonParams{
		lat: c.lat, lon: c.lon, h0: h0,
		dir: c.dir, fov: c.fov, azstep: c.azstep,
		rangeM: c.rangeM, k: c.refraction,
		minStep:  dem.finestRes(c.lat),
		matchRes: dem.coarsestRes(c.lat),
	}
	fmt.Fprintf(os.Stderr, "# vantage %.6f %.6f  h0 %.1fm amsl  res %.1fm\n",
		c.lat, c.lon, h0, p.minStep)
	cols, wrap := marchAll(dem, p)
	ridges := segmentRidges(cols, wrap)

	var sun, moon *celestial
	if c.hasTime {
		s, m := sunMoon(c.when, c.lat, c.lon)
		sun, moon = &s, &m
		fmt.Fprintf(os.Stderr, "# sun  az %7.3f el %7.3f r %.3f\n", s.az, s.el, s.radiusDeg)
		fmt.Fprintf(os.Stderr, "# moon az %7.3f el %7.3f r %.3f\n", m.az, m.el, m.radiusDeg)
	}

	if c.png == "" {
		printRidges(os.Stdout, ridges)
		return
	}
	rp := &renderParams{
		az0: c.dir - c.fov/2, fov: c.fov, azstep: c.azstep,
		pxperdeg: c.pxperdeg, rangeM: c.rangeM, hazeM: c.hazeM,
		refracted: c.refraction != 0,
	}
	var labels []peakLabel
	if c.peaks != "" {
		peaks, err := loadPeaks(c.peaks)
		if err != nil {
			log.Fatal(err)
		}
		labels = matchPeaks(peaks, cols, p)
		fmt.Fprintf(os.Stderr, "# %d of %d peaks matched\n", len(labels), len(peaks))
	}
	img := render(cols, ridges, rp, sun, moon, labels, c.maxlabels)
	if !c.noticks {
		drawTicks(img, rp)
	}
	f, err := os.Create(c.png)
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}

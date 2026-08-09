package main

import (
	"container/list"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// LV95 <-> WGS-84 by swisstopo's published approximate formulas
// ("Approximate formulas for the transformation between Swiss projection
// coordinates and WGS84", accuracy ~1 m within Switzerland).

// wgs84ToLV95 converts WGS-84 degrees to LV95 E/N meters.
func wgs84ToLV95(lat, lon float64) (E, N float64) {
	p := (lat*3600 - 169028.66) / 10000 // latitude offset from Bern, in 10000"
	l := (lon*3600 - 26782.5) / 10000
	E = 2600072.37 + 211455.93*l - 10938.51*l*p - 0.36*l*p*p - 44.54*l*l*l
	N = 1200147.07 + 308807.95*p + 3745.25*l*l + 76.63*p*p - 194.56*l*l*p + 119.79*p*p*p
	return E, N
}

// lv95ToWGS84 converts LV95 E/N meters to WGS-84 degrees.
func lv95ToWGS84(E, N float64) (lat, lon float64) {
	y := (E - 2600000) / 1000000
	x := (N - 1200000) / 1000000
	l := 2.6779094 + 4.728982*y + 0.791484*y*x + 0.1306*y*x*x - 0.0436*y*y*y
	p := 16.9023892 + 3.238272*x - 0.270978*y*y - 0.002528*x*x - 0.0447*y*y*x - 0.0140*x*x*x
	return p * 100 / 36, l * 100 / 36
}

// DEM mosaic: one or more datasets in priority order, each a set of
// GeoTIFF tiles sharing a grid. Tile headers are read at startup; rasters
// decode lazily into an LRU bounded by decoded bytes.

type demTile struct {
	path   string
	W, H   int
	x0, y0 float64 // model coordinates of the center of sample (0,0)
	sx, sy float64 // sample spacing, positive; y decreases with row
	minX, maxX,
	minY, maxY float64 // coverage
	nodata  float64 // NaN if none declared
	samples []float32
	lruEl   *list.Element
}

type demSet struct {
	lv95  bool // LV95 E/N model coordinates; else geographic lon/lat
	tiles []*demTile
	last  *demTile // single-entry cache: ray marching is highly local
}

type DEM struct {
	sets     []*demSet
	lru      *list.List // of *demTile, most recently used in front
	bytes    int64      // decoded raster bytes in memory
	maxBytes int64
}

// demFiles expands one -dem argument: a directory yields its sorted
// .tif/.tiff files, anything else is taken as a single file.
func demFiles(p string) ([]string, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return []string{p}, nil
	}
	var files []string
	for _, pat := range []string{"*.tif", "*.tiff"} {
		m, _ := filepath.Glob(filepath.Join(p, pat))
		files = append(files, m...)
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: no .tif files", p)
	}
	return files, nil
}

// openDEM builds the mosaic from -dem arguments (directories of .tif or
// explicit files), in priority order.
func openDEM(paths []string) (*DEM, error) {
	d := &DEM{lru: list.New(), maxBytes: 512 << 20}
	for _, p := range paths {
		files, err := demFiles(p)
		if err != nil {
			return nil, err
		}
		s := &demSet{}
		for _, f := range files {
			t, lv95, err := readTileHeader(f)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if len(s.tiles) == 0 {
				s.lv95 = lv95
			} else if s.lv95 != lv95 {
				return nil, fmt.Errorf("%s: mixed dialects within one dataset", f)
			}
			s.tiles = append(s.tiles, t)
		}
		d.sets = append(d.sets, s)
	}
	return d, nil
}

// readTileHeader opens f, reads the IFD, and classifies the dialect by
// coordinate magnitude: projected LV95 easting vs geographic longitude.
func readTileHeader(path string) (*demTile, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	ifd, err := OpenTIFF(f)
	if err != nil {
		return nil, false, err
	}
	w, h := ifd.WxL()
	if w == 0 || h == 0 {
		return nil, false, fmt.Errorf("zero raster size")
	}
	tie, ok := ifd.Value(ModelTiepoint).([]float64)
	if !ok || len(tie) < 6 {
		return nil, false, fmt.Errorf("no ModelTiepoint")
	}
	scale, ok := ifd.Value(ModelPixelScale).([]float64)
	if !ok || len(scale) < 2 || scale[0] <= 0 || scale[1] <= 0 {
		return nil, false, fmt.Errorf("no ModelPixelScale")
	}
	// raster type: PixelIsArea (default) or PixelIsPoint (GeoKey 1025 = 2)
	half := 0.5
	if keys, ok := ifd.Value(GeoKeyDirectory).([]uint16); ok {
		for i := 4; i+3 < len(keys); i += 4 {
			if keys[i] == 1025 && keys[i+1] == 0 && keys[i+3] == 2 {
				half = 0
			}
		}
	}
	t := &demTile{
		path: path, W: w, H: h,
		sx: scale[0], sy: scale[1],
		x0:     tie[3] + (half-tie[0])*scale[0],
		y0:     tie[4] - (half-tie[1])*scale[1],
		nodata: math.NaN(),
	}
	t.minX, t.maxX = t.x0-0.5*t.sx, t.x0+(float64(t.W)-0.5)*t.sx
	t.maxY, t.minY = t.y0+0.5*t.sy, t.y0-(float64(t.H)-0.5)*t.sy
	if nd, ok := ifd.Value(GDALNodata).(string); ok {
		if v, err := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(nd), "\x00"), 64); err == nil {
			t.nodata = v
		}
	}
	return t, math.Abs(tie[3]) > 360 || math.Abs(tie[4]) > 360, nil
}

func (s *demSet) findTile(x, y float64) *demTile {
	if t := s.last; t != nil && x >= t.minX && x < t.maxX && y >= t.minY && y < t.maxY {
		return t
	}
	for _, t := range s.tiles {
		if x >= t.minX && x < t.maxX && y >= t.minY && y < t.maxY {
			s.last = t
			return t
		}
	}
	return nil
}

// load decodes t's raster if needed and bumps it in the LRU.
func (d *DEM) load(t *demTile) error {
	if t.samples != nil {
		d.lru.MoveToFront(t.lruEl)
		return nil
	}
	f, err := os.Open(t.path)
	if err != nil {
		return err
	}
	defer f.Close()
	ifd, err := OpenTIFF(f)
	if err != nil {
		return err
	}
	samples, err := ReadSamples(ifd)
	if err != nil {
		return fmt.Errorf("%s: %w", t.path, err)
	}
	if !math.IsNaN(t.nodata) {
		nd := float32(t.nodata)
		for i, v := range samples {
			if v == nd {
				samples[i] = float32(math.NaN())
			}
		}
	}
	t.samples = samples
	t.lruEl = d.lru.PushFront(t)
	d.bytes += int64(4 * len(samples))
	for d.bytes > d.maxBytes && d.lru.Len() > 1 {
		old := d.lru.Remove(d.lru.Back()).(*demTile)
		d.bytes -= int64(4 * len(old.samples))
		old.samples, old.lruEl = nil, nil
	}
	return nil
}

// at returns the sample at integer grid position (c,r) of the grid tile t
// belongs to, following into a neighboring tile of the same set when
// (c,r) falls outside t. NaN when no tile has it.
func (d *DEM) at(s *demSet, t *demTile, c, r int) float64 {
	if c < 0 || c >= t.W || r < 0 || r >= t.H {
		x := t.x0 + float64(c)*t.sx
		y := t.y0 - float64(r)*t.sy
		nt := s.findTile(x, y)
		if nt == nil || nt == t {
			return math.NaN()
		}
		// floor(v+0.5), not Round: v = -0.5 exactly must map to 0
		return d.at(s, nt, int(math.Floor((x-nt.x0)/nt.sx+0.5)), int(math.Floor((nt.y0-y)/nt.sy+0.5)))
	}
	if err := d.load(t); err != nil {
		return math.NaN()
	}
	return float64(t.samples[r*t.W+c])
}

// Sample returns the terrain height in meters at WGS-84 (lat,lon) by
// bilinear interpolation, from the first dataset that has data there;
// NaN outside coverage or on nodata.
func (d *DEM) Sample(lat, lon float64) float64 {
	for _, s := range d.sets {
		x, y := lon, lat
		if s.lv95 {
			x, y = wgs84ToLV95(lat, lon)
		}
		t := s.findTile(x, y)
		if t == nil {
			continue
		}
		fc := (x - t.x0) / t.sx
		fr := (t.y0 - y) / t.sy
		c0, r0 := math.Floor(fc), math.Floor(fr)
		fx, fy := fc-c0, fr-r0
		v00 := d.at(s, t, int(c0), int(r0))
		v10 := d.at(s, t, int(c0)+1, int(r0))
		v01 := d.at(s, t, int(c0), int(r0)+1)
		v11 := d.at(s, t, int(c0)+1, int(r0)+1)
		v := (v00*(1-fx)+v10*fx)*(1-fy) + (v01*(1-fx)+v11*fx)*fy
		if !math.IsNaN(v) {
			return v
		}
	}
	return math.NaN()
}

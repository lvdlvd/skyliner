package main

// Offline tile decimation (-resample): reduces each input GeoTIFF by an
// integer factor to approximately the requested grid spacing, taking the
// MAX over each n×n block — a skyline tool must not lose crests, so
// mean/subsample decimation would be wrong. Output is plain uncompressed
// float32 with the tie point preserved and the pixel scale multiplied,
// re-runnable at any -resample scale from the original data.

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
)

// resampleAll decimates every tile of the -dem arguments into dstDir.
func resampleAll(paths []string, dstDir string, targetRes float64) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	var files []string
	for _, p := range paths {
		f, err := demFiles(p)
		if err != nil {
			return err
		}
		files = append(files, f...)
	}
	for i, src := range files {
		if err := resampleFile(src, filepath.Join(dstDir, filepath.Base(src)), targetRes); err != nil {
			return fmt.Errorf("%s: %w", src, err)
		}
		if (i+1)%100 == 0 || i+1 == len(files) {
			log.Printf("resampled %d/%d tiles", i+1, len(files))
		}
	}
	return nil
}

func resampleFile(src, dst string, targetRes float64) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	ifd, err := OpenTIFF(f)
	if err != nil {
		return err
	}
	w, h := ifd.WxL()
	tie, ok := ifd.Value(ModelTiepoint).([]float64)
	if !ok || len(tie) < 6 {
		return fmt.Errorf("no ModelTiepoint")
	}
	scale, ok := ifd.Value(ModelPixelScale).([]float64)
	if !ok || len(scale) < 2 {
		return fmt.Errorf("no ModelPixelScale")
	}
	point := false
	if keys, ok := ifd.Value(GeoKeyDirectory).([]uint16); ok {
		for i := 4; i+3 < len(keys); i += 4 {
			if keys[i] == 1025 && keys[i+1] == 0 && keys[i+3] == 2 {
				point = true
			}
		}
	}
	var nodata float64 = math.NaN()
	if nd, ok := ifd.Value(GDALNodata).(string); ok {
		fmt.Sscanf(nd, "%g", &nodata)
	}
	samples, err := ReadSamples(ifd)
	if err != nil {
		return err
	}

	// meters per source cell: projected scales are meters already,
	// geographic ones are degrees of longitude
	res := scale[0]
	if math.Abs(tie[3]) <= 360 && math.Abs(tie[4]) <= 360 {
		res *= mPerDegLonEq * math.Cos(tie[4]*dtr)
	}
	n := int(math.Round(targetRes / res))
	if n < 1 {
		n = 1
	}
	W2, H2 := (w+n-1)/n, (h+n-1)/n
	out := make([]float32, W2*H2)
	for oy := 0; oy < H2; oy++ {
		for ox := 0; ox < W2; ox++ {
			m := float32(math.Inf(-1))
			any := false
			for y := oy * n; y < (oy+1)*n && y < h; y++ {
				for x := ox * n; x < (ox+1)*n && x < w; x++ {
					v := samples[y*w+x]
					if float64(v) == nodata || v != v {
						continue
					}
					if v > m {
						m = v
					}
					any = true
				}
			}
			if !any {
				m = -9999
			}
			out[oy*W2+ox] = m
		}
	}
	return writeGeoTIFF(dst, W2, H2,
		[6]float64{tie[0], tie[1], tie[2], tie[3], tie[4], tie[5]},
		scale[0]*float64(n), scale[1]*float64(n), point, out)
}

// writeGeoTIFF writes a minimal little-endian float32 GeoTIFF: single
// uncompressed strip, nodata -9999.
func writeGeoTIFF(path string, w, h int, tie [6]float64, sx, sy float64,
	pixelIsPoint bool, samples []float32) error {
	le := binary.LittleEndian
	data := make([]byte, 4*len(samples))
	for i, v := range samples {
		le.PutUint32(data[4*i:], math.Float32bits(v))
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
	rasterType := 1
	if pixelIsPoint {
		rasterType = 2
	}
	gk := make([]byte, 16)
	for i, v := range []int{1, 1, 0, 1, 1025, 0, 1, rasterType} {
		le.PutUint16(gk[2*i:], uint16(v))
	}
	nodata := append([]byte("-9999"), 0)

	type ent struct {
		tag, typ uint16
		count    uint32
		val      []byte
	}
	entries := []ent{
		{256, 3, 1, u16(w)},
		{257, 3, 1, u16(h)},
		{258, 3, 1, u16(32)},
		{259, 3, 1, u16(1)},
		{262, 3, 1, u16(1)},
		{273, 4, 1, nil}, // strip offset, patched below
		{277, 3, 1, u16(1)},
		{278, 3, 1, u16(h)},
		{279, 4, 1, u32(len(data))},
		{339, 3, 1, u16(3)},
		{33550, 12, 3, f64s(sx, sy, 0)},
		{33922, 12, 6, f64s(tie[0], tie[1], tie[2], tie[3], tie[4], tie[5])},
		{34735, 3, 8, gk},
		{42113, 2, uint32(len(nodata)), nodata},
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
	buf = append(buf, u32(0)...)
	buf = append(buf, ext...)
	buf = append(buf, data...)
	return os.WriteFile(path, buf, 0o644)
}

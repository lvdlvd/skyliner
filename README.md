# skyliner — terrain silhouette panoramas from DEMs

**Repo:** `github.com/lvdlvd/skyliner` · **Language:** Go, stdlib only

`skyliner` reads digital elevation models (swisstopo swissALTI3D and/or
JAXA AW3D30 GeoTIFF tiles) and, for a given vantage point, computes the
terrain silhouette panorama: every visible ridge line, expressed in
horizontal (topocentric) coordinates — azimuth with respect to true
north, elevation angle above the astronomical horizon — with earth
curvature and atmospheric refraction taken into account. Output is a
set of per-ridge tables and optionally a rendered PNG. Given a date and
time it also places the sun and the moon in the same coordinate frame.

Motivating use case: the partial solar eclipse of Wed 2026-08-12,
first contact ~19:25 CEST, sun around azimuth 280° at ~11° elevation,
setting eclipsed around 20:38 near azimuth 293° (JPL Horizons-verified
for the acceptance point). From a candidate viewing spot in the
mountains, will a ridge on the WNW horizon block the show?

## 1. Functional requirements

### Inputs

- **DEM datasets.** One or more directories (or explicit file lists) of
  GeoTIFF tiles. Two dialects are recognized automatically per file:
  - *swissALTI3D*: LV95 / EPSG:2056 projected coordinates, heights in
    the Swiss national height frame (treated as orthometric).
  - *AW3D30*: geographic WGS-84 lat/lon grid, 1°×1° tiles, heights
    above the EGM96 geoid (also treated as orthometric).
  Datasets are queried in the order given on the command line; the
  first one that covers a query point wins (so `swisstopo,aw3d30`
  gives Swiss precision inside CH and AW3D30 across the border).
  Mixing height datums introduces sub-2 m steps at the border —
  negligible at the distances where the border matters.
- **Vantage point.** `-at` accepts decimal degrees (`46.11211 8.83053`
  or `46.11211N 8.83053E`), degrees decimal minutes
  (`46°06.727'N 8°49.832'E`), or degrees minutes decimal seconds
  (`46°06'43.6"N 8°49'49.9"E`). ASCII substitutes `d`/`'`/`"` and
  `deg`/`min`/`sec` are accepted; sign or hemisphere letter both work.
- **Observer altitude.** `-alt` takes a number with unit `m` or `ft`
  and reference `agl` or `amsl`, e.g. `-alt "5m agl"`,
  `-alt "6900ft amsl"`. Default: the DEM surface elevation at the
  vantage point (i.e. `0m agl`). AGL is relative to the DEM surface.
- **Date/time.** `-time` in RFC 3339 (`2026-08-12T19:25:00+02:00`).
  Optional; when present, sun and moon positions are computed and, in
  PNG mode, rendered.
- **Window.** `-dir` (compass azimuth of window center, degrees true)
  and `-fov` (full window width, degrees). Default: full 360°.
- **Range.** `-range` maximum ray distance (default 300 km — generous
  for Alpine visibility).
- **Options.** `-azstep` azimuth sampling (default 0.05°), `-refraction`
  refraction coefficient k (default 0.13, `0` to disable), `-haze`
  characteristic haze length (0 = off), `-peaks` peak-name TSV file,
  `-png` output image path, image geometry flags (§4).

### Outputs

- **Tables (default, stdout).** One table per continuously visible
  ridge segment, ordered far to near (painter's z-order). Header line
  per segment with segment id, mean distance, azimuth span; then rows
  `az_deg  el_deg  dist_km`, one per azimuth sample. Elevation angles
  may be negative: ridges below the astronomical horizon (visible from
  a high vantage point looking down) are first-class citizens.
- **PNG (optional).** Equirectangular panel: x = azimuth over the
  window, y = elevation angle, linear scale. Sky white (or light
  gradient); each ridge layer filled in a shade of blue that lightens
  with distance; 1-px black crest edges; optional haze desaturation;
  a thin dashed line at el = 0 (the astronomical horizon); sun and
  moon drawn as disks at true angular size (~0.5°) with distinct
  outline colors, so near-eclipse geometry is visually apparent.
  Azimuth and elevation ticks with numbers line the frame (azimuth
  along the bottom, elevation along the left, stubs mirrored opposite)
  at automatically chosen round steps; they are drawn white below the
  astronomical horizon (over terrain) and black above it (over sky).
  `-noticks` suppresses them.
- **Peak labels (optional).** Names of the most prominent visible
  peaks, uncluttered (greedy placement, collision-avoided, capped
  count).

### Non-goals

- Not an eclipse-circumstance calculator. The ephemeris places the
  disks to a few arc-minutes — ample for "is it behind that ridge",
  useless for contact times. Use published circumstances for timing.
- No vegetation/building heights: both DEMs are (near-)bare-earth
  surface models; a forest on the skyline adds ~20–30 m the tool
  doesn't see. At 5 km that's ~0.3°; keep margin for nearby ridges.
- No ellipsoidal geodesics: spherical earth with the Gaussian radius
  of curvature at the vantage point. Azimuth/distance errors are far
  below the DEM and refraction noise floor at ≤300 km.

## 2. Core algorithm

Everything is computed per azimuth ray; there is no global 3-D scene.

### 2.1 Geometry of a ray

Fix the observer at geodetic (φ₀, λ₀), height h₀ (orthometric, from
`-alt`). Let R be the Gaussian earth radius at φ₀ (≈ 6367 km at 46°N).
For azimuth α and ground distance s, the sample point (φ, λ) follows
from the direct spherical geodesic formula with angular distance
ψ = s/R. The DEM is sampled bilinearly at (φ, λ) (converted to LV95
first when the covering dataset is swissALTI3D) giving terrain
height h.

The elevation angle of that point above the observer's local
horizontal, on a sphere, is exact:

    tan(el) = ( (R+h)·cos ψ − (R+h₀) ) / ( (R+h)·sin ψ )

Atmospheric refraction bends grazing rays toward the earth, making
distant terrain appear higher. Standard practice for terrestrial
sightlines: replace R by an effective radius R_eff = R/(1−k) in the
formula above, with refraction coefficient k ≈ 0.13 (flag-tunable;
warm evening air over ridges is exactly when k wanders, so treat the
last ~0.05° as uncertain). The same convention is used when placing
sun and moon (§2.4) so terrain and sky share one refraction model.

### 2.2 Ray marching and silhouette crests

March s from s_min (a few DEM cells) to `-range`. The radial step
grows with distance, Δs = max(demRes, s·Δα_rad), so radial and lateral
sampling densities match and near terrain isn't under-sampled while
far terrain isn't over-sampled. Total work for 360° at 0.05° and
300 km is a few tens of millions of DEM lookups — seconds, given a
cheap `Sample(φ,λ)` (§3).

Track the running maximum elevation angle m along the ray. A sample
is *visible* iff el > m. Visibility comes in contiguous runs; each run
ends at a **silhouette crest**: the last visible sample before the
terrain falls away behind itself (or the ray ends — the final crest is
the skyline). Record every crest as (α, el, s, h).

Key invariant that the renderer exploits: **along one ray, successive
crests have strictly increasing elevation angle** — a later run only
begins by exceeding the previous maximum. So per azimuth column, the
crest list is simultaneously ordered near→far and low→high.

### 2.3 Ridge segmentation and z-order

Crests from adjacent azimuth columns are linked into ridge polylines
when they plausibly belong to the same physical ridge: relative
distance step below a threshold (default |Δs|/s < 10%) and elevation
step below a threshold (default 0.5°). Each maximal chain is one
"continuously visible ridge" — one output table. Segments are emitted
sorted by mean distance, descending (far first), which is the painter's
order.

### 2.4 Sun and moon

Compact Meeus-style ephemerides, implemented in place (~200 lines):
low-precision solar position (good to ~0.01°) and a truncated
ELP-2000/82 lunar series (dominant periodic terms, good to a few
arc-minutes). Both are converted to topocentric az/el for the
observer; for the moon this **must** include horizontal parallax
(up to ~1° — omitting it would visibly misplace the disks relative to
each other during the eclipse). Apparent elevation then gets the same
refraction treatment as the terrain (Bennett's formula matches the
effective-radius convention to well within our error budget near the
horizon). ΔT is approximated by a published polynomial (~72 s in
2026); its effect on position is negligible for rendering.

### 2.5 Rendering (PNG)

Image x spans the azimuth window, y spans [min el − pad, max el + pad]
over all crests (plus sun/moon if present), linear in degrees, same
scale on both axes by default (overridable). Per azimuth column, paint
crests **farthest first**: fill from that crest's y down to the bottom
of the image with the layer color; nearer (lower, by the §2.2
invariant) crests overpaint. This per-column painter's fill is exact —
no polygon sorting, no intersections. Then stroke the ridge polylines
in black, draw the el = 0 line, the celestial disks, and labels.

Color: fill hue is a fixed blue; lightness interpolates with distance
from near-dark at s = 0 to near-sky at `-range`. Haze (`-haze L`):
blend each layer toward the sky color with weight 1 − exp(−s/L), and
desaturate by the same factor — the classic single-scattering
approximation, one parameter, visually convincing.

### 2.6 Peak names

Input: a TSV of `name  lat  lon  elev_m`. Suggested sources (both
free): swisstopo **swissNAMES3D** (open data; filter to summit
classes) for CH, and **GeoNames** (`CH.txt`/`allCountries` filtered to
feature codes `T.PK`, `T.PKS`, `T.MT`) beyond. A tiny helper script or
documented one-liner produces the TSV; the tool itself only reads TSV.
Each peak is projected to (α, el, s) with §2.1; it is matched to a
crest if a crest exists within ±2 DEM cells of its distance and ±0.2°
of its elevation at that azimuth (tolerances flag-tunable — named
summits are often a few cells off the DEM-visible crest). Matched
peaks are ranked by a prominence proxy: their elevation angle minus
the median skyline elevation in a ±2° neighborhood, weighted against
clutter. Labels are placed greedily by rank with rectangle collision
tests, vertical leader lines to the crest, hard cap via `-maxlabels`
(default 12 per 60° of window).

## 3. Code layout

Style rules of the house apply: code stays in place until it meets the
re-usability bar; no premature functions, files, or submodules; no
third-party dependencies — `image/png` and friends are stdlib, the
GeoTIFF reader is reused from vnavigator, and LV95↔WGS-84 conversion
is the published swisstopo approximation formulas (~1 m, ~40 lines)
implemented inline.

Single `package main`:

    go.mod
    main.go        flags, coordinate/altitude/time parsing, orchestration,
                   table output
    geotiff.go     GeoTIFF reader, imported from vnavigator (verbatim or
                   lightly trimmed; keep its tests)
    dem.go         dataset detection (LV95 vs geographic grid), tile
                   mosaic with lazy load + small LRU of decoded tiles,
                   bilinear Sample(lat,lon) (meters, NaN outside),
                   LV95<->WGS84 approximation
    horizon.go     ray geometry, marching, crest extraction, ridge
                   segmentation
    ephem.go       sun + moon topocentric az/el, refraction, ΔT
    render.go      PNG: column fills, edges, disks, haze, labels
    *_test.go      alongside each file

`main.go` owns all parsing because none of it is reusable yet. If the
label placer or the ephemeris grows past ~300 lines it may earn its
own file split, not before.

## 4. CLI

    skyliner -dem swisstopo/,aw3d30/ \
        -at '46°06'\''43.6"N 8°49'\''49.9"E' \
        [-alt "2m agl"] \
        [-time 2026-08-12T19:25:00+02:00] \
        [-dir 300 -fov 60] \
        [-range 300km] [-azstep 0.05] [-refraction 0.13] \
        [-png pano.png] [-pxperdeg 20] [-noticks] \
        [-haze 100km] \
        [-peaks names.tsv] [-maxlabels 12]

No `-png` → tables to stdout. `-dir`/`-fov` default to 0/360.
Distances accept `km` or `m` suffixes; bare numbers are meters.

### Tile decimation

    skyliner -resample 10m -dem swisstopo2m/ -out swisstopo10m/

Offline pre-decimation for over-resolved inputs (0.5/2 m swissALTI3D is
overkill for panoramas — ~10 m is plenty). Each tile is reduced by an
integer factor to approximately the requested spacing, taking the
**max** over each block — a skyline tool must not lose crests, so mean
or subsample decimation would be wrong. Output is plain uncompressed
float32 with the tie point preserved and the pixel scale multiplied;
nodata stays nodata. Re-run from the originals to get any other scale.
This is a one-shot batch step, not a pyramid engine; the panorama run
then just points `-dem` at the decimated directory.

## 4b. Data sources and attribution

The rendered examples use:

- **swissALTI3D** © [swisstopo](https://www.swisstopo.admin.ch/), Swiss
  open government data (free use with source attribution).
- **Copernicus DEM GLO-30** © DLR e.V. 2010–2014 and © Airbus Defence
  and Space GmbH 2014–2018, provided under COPERNICUS by the European
  Union and ESA.
- Peak names from **[GeoNames](https://www.geonames.org/)**, CC BY 4.0.
- LV95 test vectors from the swisstopo REFRAME service; ephemeris
  cross-checked against **JPL Horizons**.

The `dat/` data directory is not part of the repository;
`./fetch-dat.sh` populates it (Copernicus GLO-30 keylessly from the
AWS open-data bucket, GeoNames country dumps, and the derived
`peaks.tsv`). `./fetch-dat.sh swiss` additionally downloads the
swissALTI3D 2 m block behind the Lägern/Uetliberg examples (~3,300
tiles, ~3.5 GB, ~20 minutes) from the swisstopo STAC API and decimates
it to `dat/swiss10m/`; set `SWISS2M_SRC` to skip the download if you
already have the tiles.

## License

Public domain — see `UNLICENSE`. The DEM and place-name *data* the
tool downloads keep their own terms listed above.

## 5. Acceptance scenario

    skyliner -dem swisstopo/,aw3d30/ \
        -at '46°06'\''43.6"N 8°49'\''49.9"E' \
        -time 2026-08-12T19:25:00+02:00 \
        -dir 300 -fov 60 -png eclipse.png -haze 120km -peaks ch.tsv

Expected: sun disk near azimuth 279.6°, elevation ≈ +11.4°; moon disk
overlapping it to within a fraction of a degree (first contact); the
WNW skyline of the Ticino/Valais Alps rendered in receding blues; the
sun's descending track can be probed by re-running with later `-time`
values through ~20:40 (by then az ≈ 293°, geometric el ≈ −1°) to check
it stays clear of the skyline until geometric sunset.

First light (2026-08-09), rendered from Copernicus GLO-30 tiles
(`dat/cop30/`, fetched keylessly from the AWS open-data bucket as a
stand-in for AW3D30, same geographic-GeoTIFF dialect) with a GeoNames
CH/IT/FR/DE/AT peaks TSV (`dat/peaks.tsv`):

![eclipse first contact over the Valais skyline](eclipse.png)

Verdict for this vantage: at first contact the sun is ~9° clear of the
skyline; by ~20:25 CEST the still-eclipsed sun grazes the Monte Leone
ridge (skyline el ≈ +1.5° there), so it sets behind terrain well
before geometric sunset — the last quarter hour of the show is lost.

A second example, same instant, seen from 47.4812904 8.4006505 — the
south slope of the Lägern, a few tens of meters below the Burghorn
crest (swissALTI3D 10 m near field via `-dem dat/swiss10m,dat/cop30`):

![eclipse first contact from the Lägern south slope](eclipse_47.481N8.401E.png)

The local ridge flank fills the window from az ~286° upward to +13°;
only az 270–285° opens to the distant Jura. The sun clears it at first
contact (el 12° vs a ~2° skyline), but its descending track meets the
rising flank near az 289° — from this spot the eclipsed sun disappears
behind the hill around 20:15 CEST, a good 25 minutes before it would
set behind the Black-Forest horizon. Walking up to the crest buys
those minutes back — from the Burghorn summit 500 m west
(`-at '47.4818 8.394'`, 863 m) the same window opens clear to the
Vosges 130 km out (Ballon d'Alsace on the skyline at ~0.3°) and the
Black Forest to the right, and the eclipsed sun stays visible all the
way to geometric sunset:

![eclipse first contact from the Burghorn (Lägern crest)](eclipse_laegern_crest.png)

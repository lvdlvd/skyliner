#!/bin/sh
# Populates dat/ with the datasets the README examples use:
#
#   dat/cop30/     Copernicus GLO-30 DEM, 20 one-degree tiles covering
#                  lat 45..49 lon 5..10 (keyless, AWS open-data bucket)
#   dat/peaks.tsv  GeoNames CH/IT/FR/DE/AT summits (name lat lon elev)
#   dat/swiss10m/  swissALTI3D 2 m tiles for the Laegern/Uetliberg
#                  examples, block-max decimated to 10 m -- only with
#                  the "swiss" argument: the 2 m source download is
#                  ~3,300 tiles / ~3.5 GB in 34 STAC pages, about 20
#                  minutes (the 10 m result is ~130 MB)
#
# Usage:  ./fetch-dat.sh [swiss]
#
# Every step skips files that already exist, so reruns are cheap and a
# broken download resumes where it stopped. If SWISS2M_SRC is set to a
# directory that already holds swissALTI3D 2 m tiles, the swiss step
# decimates from there instead of downloading. SWISS_BBOX (WGS84
# lonmin,latmin,lonmax,latmax) selects a different region than the
# default Zurich-area block; note dat/swiss10m only ever covers what
# was fetched -- list dat/cop30 after it in -dem for everything else.

set -eu
cd "$(dirname "$0")"

mkdir -p dat/cop30

# --- Copernicus GLO-30 -------------------------------------------------
for lat in 45 46 47 48; do
    for lon in 005 006 007 008 009; do
        n="Copernicus_DSM_COG_10_N${lat}_00_E${lon}_00_DEM"
        f="dat/cop30/$n.tif"
        if [ ! -f "$f" ]; then
            echo "fetch $n"
            curl -fsS -o "$f" "https://copernicus-dem-30m.s3.amazonaws.com/$n/$n.tif"
        fi
    done
done

# --- GeoNames peak list ------------------------------------------------
for cc in CH IT FR DE AT; do
    if [ ! -f "dat/$cc.txt" ]; then
        echo "fetch GeoNames $cc"
        curl -fsS -o "dat/$cc.zip" "https://download.geonames.org/export/dump/$cc.zip"
        unzip -o -q "dat/$cc.zip" "$cc.txt" -d dat/
        rm "dat/$cc.zip"
    fi
done
awk -F'\t' '$8=="PK"||$8=="PKS"||$8=="MT" {
    e=$16; if (e==""||e==0) e=$17; if (e>0) print $2"\t"$5"\t"$6"\t"e
}' dat/CH.txt dat/IT.txt dat/FR.txt dat/DE.txt dat/AT.txt > dat/peaks.tsv
echo "peaks.tsv: $(wc -l < dat/peaks.tsv) summits"

# --- swissALTI3D 10 m (optional) ---------------------------------------
if [ "${1:-}" = "swiss" ]; then
    src="${SWISS2M_SRC:-dat/swiss2m}"
    if [ ! -d "$src" ]; then
        # 2 m tiles for LV95 E2669..2717 N1223..1284, via the swisstopo
        # STAC API (cursor-paginated); ~1900 tiles, ~8 GB
        mkdir -p dat/swiss2m
        bbox="${SWISS_BBOX:-8.33,47.15,8.98,47.71}"
        url="https://data.geo.admin.ch/api/stac/v0.9/collections/ch.swisstopo.swissalti3d/items?bbox=$bbox&limit=100"
        page_no=0
        while [ -n "$url" ]; do
            page_no=$((page_no + 1))
            page=$(curl -fsS "$url" | tr -d '\n')
            for u in $(printf '%s' "$page" |
                    grep -o '"href":"[^"]*_2_2056_[^"]*\.tif"' |
                    sed 's/^"href":"//;s/"$//'); do
                f="dat/swiss2m/$(basename "$u")"
                [ -f "$f" ] || curl -fsS -o "$f" "$u"
            done
            echo "swissALTI3D page $page_no done"
            url=$(printf '%s' "$page" |
                grep -o '"rel":"next","href":"[^"]*"' |
                sed 's/.*"href":"//;s/"$//' || true)
        done
        src=dat/swiss2m
    fi
    echo "decimating $src to dat/swiss10m"
    go run . -resample 10m -dem "$src" -out dat/swiss10m
    echo "done; dat/swiss2m may be deleted to reclaim space"
fi

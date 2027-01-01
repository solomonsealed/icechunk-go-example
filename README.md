# CTrees biomass in RustGIS, read with icechunk-go

[CTrees' 100 m aboveground biomass](https://registry.opendata.aws/ctrees-agb-100m-global/)
is a public Icechunk repository on S3. [RustGIS](https://rustgis.app) 0.14 reads
Zarr, but not Icechunk. This example puts
[icechunk-go](https://github.com/solomonsealed/icechunk-go) between the two: it
serves the repository as a Zarr v3 store, on your computer or as a Cloudflare
Worker. Nothing is copied or converted.

```
CTrees on S3 (Icechunk)  →  icechunk-go (this example)  →  RustGIS (Zarr)
```

[ICECHUNK-CTREES-ARD.md](ICECHUNK-CTREES-ARD.md) explains Icechunk, the Go port,
the dataset, and what CTrees' ARD branches are.

## On your computer

Needs Go ≥ 1.26 and RustGIS for the desktop.

```sh
go run github.com/solomonsealed/icechunk-go-example@latest
# http://localhost:8080/zarr/Q0GD2YB5Y727KYMGCW70
```

In RustGIS, choose **Home › Add › Add Data › Zarr…**, paste the address, connect,
and pick `aboveground_biomass/25x/agb` and a year. Or from the command line:

```sh
# the world in 2025, in cells of 2.5 km
rustgis-cli run --cmd 'layer.addZarr={"url":"http://localhost:8080/zarr/Q0GD2YB5Y727KYMGCW70","variable":"aboveground_biomass/25x/agb","index":{"time":25}}'

# Paradise, California in 2019, in the full 100 m
rustgis-cli run --cmd 'layer.addZarr={"url":"http://localhost:8080/zarr/Q0GD2YB5Y727KYMGCW70","variable":"aboveground_biomass/agb","index":{"time":19},"bbox":[-121.7,39.7,-121.5,39.85]}'
```

`"time": true` instead of `"index"` follows RustGIS's time slider, from 2000 to
2025. `-ref` serves another branch, tag or snapshot, and `-addr` another address.

## Which level to add

RustGIS reads at most 4,096 chunks for a layer, and as many cells as fit in
memory: 32 million in the browser. So the full map doesn't open at once:

| Variable in `aboveground_biomass/` | Cell | Cells | In the browser | On the desktop |
| --- | --- | --- | --- | --- |
| `625x/agb` | 62 km | 648 × 324 | yes | yes |
| `125x/agb` | 12 km | 3,240 × 1,620 | yes | yes |
| `25x/agb` | 2.5 km | 16,200 × 8,100 | no | yes |
| `5x/agb` | 500 m | 81,000 × 40,500 | no | with a `bbox` |
| `agb` | 100 m | 405,000 × 202,500 | no | with a `bbox` |

Values are in Mg/ha. `uncertainty` has the same levels. In the browser, draw a box
on the [map](#the-map) to get the finer levels.

## What the store adds

`icechunk-go serve` gives the same Zarr keys. [store/](store/) changes two things
in the metadata, and passes the chunks on as they are stored:

- **Every group lists its arrays.** Otherwise RustGIS has to be told the path of
  each, which its dialog can't do. The list stored in CTrees' repository is of
  arrays that are gone.
- **Dates are `int64` with CF units**, not `numpy.datetime64`, which RustGIS
  doesn't read. The stored bytes are the same.

It also credits CTrees in the attributes of the root group.

## The map

[icechunk.geographyart.com](https://icechunk.geographyart.com) is the same store as
a Worker, with a map to draw a box on (shift-drag, or the box button, then drag).
**RustGIS** in the box's card opens that box in RustGIS's web app as a GeoTIFF, at
the finest level that is at most 1,024 cells across: 100 m for a box of up to 0.9°.
**RustGIS** in the last line opens the whole store.

**Change** colours each cell by how much its biomass changed between two years:
red for loss, blue for gain, clear within ±10 t/ha, full colour at ±150 t/ha. The
card gives the mean change, the share of the area that lost or gained at least
10 t/ha, and the net change in tonnes. **Biomass** shows one year: the
area-weighted mean in t/ha, the typical per-pixel uncertainty and the total. Both
show the mean for every year. The branch menu switches between `ard-overviews`,
`ard`, `main` and the tags; `main` shows biomass ten times too high on purpose,
which is what the `ard` branches fix.

| Route | Returns |
| --- | --- |
| `GET /zarr/<ref>/<key>` | the repository as a Zarr v3 store |
| `GET /api/meta?ref=ard-overviews` | branches, tags, the ref's snapshot id, levels, years, CF decoding |
| `GET /api/region?ref=&bbox=w,s,e,n&year=2025` | one year over the box, at the finest level ≤ `MAX_CELLS` (1024) cells across: little-endian int16, with level, bounds, decoding and summary in the `x-region` header. `&var=uncertainty`, `&format=tif` |
| `GET /api/region?…&year=2025&from=2000[&band=10]` | the change from `from` to `year` instead (`year − from`, same encoding; fill unless valid in both years), with the area that lost or gained at least `band` t/ha and the net change in the summary |
| `GET /api/region/<name>.tif?…` | the GeoTIFF under a name, which RustGIS gives the layer |
| `GET /api/series?ref=&bbox=w,s,e,n` | mean `agb` and `uncertainty` for every year, from the coarsest overview ≥ 16 cells across; 422 on refs without overviews |

`ref` is a branch, tag or snapshot id. Responses for a snapshot id are cached for a
year. Any page may read all routes (CORS).

## Code

| Path | What |
| --- | --- |
| [main.go](main.go) | The server for your computer |
| [worker.go](worker.go) | The Worker (`GOOS=js GOARCH=wasm`): routes, ref resolution, caching headers |
| [store/](store/) | The repository as a Zarr store for RustGIS, used by both |
| [biomass/](biomass/) | The map's reads with [geozarr-go](https://github.com/solomonsealed/geozarr-go): levels, windows, area-weighted stats, GeoTIFF |
| [worker.mjs](worker.mjs) | Starts Go, caches S3 objects and responses in Cloudflare's cache |
| [public/](public/) | The page: MapLibre, one card, no framework |

```sh
go test ./...
CTREES_LIVE=1 go test ./... -run Live  # reads the real repository on S3
npm install && npm run dev             # the Worker on :8787
```

## Deploy

The default environment is staging:

| | Worker | Address |
| --- | --- | --- |
| `npm run deploy` | `geographyart-icechunk-staging` | https://icechunk-staging.geographyart.com |
| `npm run deploy:production` | `geographyart-icechunk` | https://icechunk.geographyart.com |

The Worker is 3.6 MB gzipped, more than the 3 MB of Cloudflare's free plan. It has
no bindings or secrets; it reads the bucket anonymously, and every S3 request names
it in its `User-Agent` (`WORKLOAD`).

## Data

CTrees, *Global aboveground biomass 100 m, 2000–2025*, CC BY 4.0. Yang et al.
2026, EarthArXiv, https://doi.org/10.31223/X5KJ4Q.

## License

The code is MIT; see [LICENSE](LICENSE). The data is CTrees', under CC BY 4.0.

package store

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"

	geozarr "github.com/solomonsealed/geozarr-go"
	"github.com/solomonsealed/geozarr-go/icechunksrc"
	icechunk "github.com/solomonsealed/icechunk-go"
	"github.com/solomonsealed/icechunk-go/icezarr"
	"github.com/solomonsealed/icechunk-go/serve"
	"github.com/solomonsealed/icechunk-go/storage"
	"github.com/solomonsealed/icechunk-go/storage/httpstore"
	zarr "github.com/solomonsealed/zarr-go"
)

const datetime64 = `{"zarr_format":3,"node_type":"array","shape":[2],
  "data_type":{"name":"numpy.datetime64","configuration":{"unit":"D","scale_factor":1}},
  "chunk_grid":{"name":"regular","configuration":{"chunk_shape":[2]}},
  "chunk_key_encoding":{"name":"default","configuration":{"separator":"/"}},
  "fill_value":-9223372036854775808,
  "codecs":[{"name":"bytes","configuration":{"endian":"little"}}],
  "attributes":{"axis":"T"},"dimension_names":["time"]}`

// testService serves a small repository made as CTrees': the root lists
// arrays that are gone, and time is a numpy.datetime64.
func testService(t *testing.T) *Service {
	t.Helper()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	repo, err := icechunk.Create(ctx, storage.NewMemory(nil), nil)
	check(err)
	w, err := repo.WritableSession(ctx, "main")
	check(err)
	check(w.CreateNode(ctx, "/", []byte(`{"zarr_format":3,"node_type":"group","attributes":{"title":"kept"},
	  "consolidated_metadata":{"kind":"inline","must_understand":false,"metadata":{"gone":{"zarr_format":3,"node_type":"group"}}}}`)))
	check(w.CreateGroup(ctx, "/biomass", nil))
	check(w.CreateGroup(ctx, "/biomass/5x", map[string]any{
		"spatial:dimensions": []any{"y", "x"}, "spatial:shape": []any{2, 3},
		"spatial:transform": []any{1, 0, 10, 0, -1, 50}, "proj:code": "EPSG:4326",
	}))
	agb, err := icezarr.CreateArray(ctx, w, "/biomass/5x/agb", zarr.ArraySpec{
		Shape: []uint64{2, 2, 3}, ChunkShape: []uint64{1, 2, 3}, DataType: "int16", FillValue: int16(-9999),
		DimensionNames: []string{"time", "y", "x"}, Attributes: map[string]any{"scale_factor": 0.1, "_FillValue": -9999},
	}, nil)
	check(err)
	nd, err := zarr.FromSlice([]uint64{2, 2, 3}, []int16{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, -9999})
	check(err)
	check(agb.Write(ctx, []uint64{0, 0, 0}, nd))
	check(w.CreateNode(ctx, "/biomass/5x/time", []byte(datetime64)))
	days, err := zarr.FromSlice([]uint64{2}, []int64{10957, 20089}) // 2000-01-01, 2025-01-01
	check(err)
	check(w.SetChunk(ctx, "/biomass/5x/time", []uint32{0}, days.Data))
	_, err = w.Commit(ctx, "data", nil)
	check(err)
	return &Service{Service: &serve.Service{Repo: repo}, Attributes: map[string]any{"title": "not used", "license": "CC-BY-4.0"}}
}

func do(t *testing.T, s *Service, method, path, rng string) *serve.Response {
	t.Helper()
	u, err := url.Parse("http://localhost" + path)
	if err != nil {
		t.Fatal(err)
	}
	return s.Handle(context.Background(), &serve.Request{Method: method, URL: u, Header: map[string]string{"range": rng}})
}

// served is the Zarr store that a client sees over HTTP.
type served struct {
	t   *testing.T
	s   *Service
	ref string
}

func (c served) Get(_ context.Context, key string, r zarr.ByteRange) ([]byte, bool, error) {
	resp := do(c.t, c.s, "GET", "/zarr/"+c.ref+"/"+key, "")
	if resp.Status == 404 {
		return nil, false, nil
	}
	if resp.Status != 200 {
		c.t.Fatalf("%s: %d %s", key, resp.Status, resp.Body)
	}
	m := zarr.NewMemoryStore()
	if err := m.Set(context.Background(), key, resp.Body); err != nil {
		return nil, false, err
	}
	return m.Get(context.Background(), key, r)
}

type document struct {
	Attributes   map[string]any `json:"attributes"`
	DataType     any            `json:"data_type"`
	Consolidated struct {
		Metadata map[string]document `json:"metadata"`
	} `json:"consolidated_metadata"`
}

func parse(t *testing.T, resp *serve.Response) document {
	t.Helper()
	var d document
	if resp.Status != 200 {
		t.Fatalf("%d %s", resp.Status, resp.Body)
	}
	if err := json.Unmarshal(resp.Body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestGroupsListTheirMembers(t *testing.T) {
	s := testService(t)
	d := parse(t, do(t, s, "GET", "/zarr/main/zarr.json", ""))
	var names []string
	for n := range d.Consolidated.Metadata {
		names = append(names, n)
	}
	slices.Sort(names)
	if want := []string{"biomass", "biomass/5x", "biomass/5x/agb", "biomass/5x/time"}; !slices.Equal(names, want) {
		t.Errorf("listed %v, want %v", names, want)
	}
	if d.Attributes["title"] != "kept" || d.Attributes["license"] != "CC-BY-4.0" {
		t.Errorf("attributes %v", d.Attributes)
	}
	if g := parse(t, do(t, s, "GET", "/zarr/main/biomass/zarr.json", "")); len(g.Consolidated.Metadata) != 3 || g.Consolidated.Metadata["5x/agb"].DataType != "int16" {
		t.Errorf("biomass lists %v", g.Consolidated.Metadata)
	}
	// A listed document is the one that its own key gives.
	listed, own := d.Consolidated.Metadata["biomass/5x/time"], parse(t, do(t, s, "GET", "/zarr/main/biomass/5x/time/zarr.json", ""))
	for _, d := range []document{listed, own} {
		if d.DataType != "int64" || d.Attributes["units"] != "days since 1970-01-01" || d.Attributes["axis"] != "T" {
			t.Errorf("time is %v with %v", d.DataType, d.Attributes)
		}
	}
}

// The dates and values through the store are those of the repository.
func TestReadsAsTheRepository(t *testing.T) {
	ctx := context.Background()
	s := testService(t)
	sess, err := s.Repo.ReadonlySession(ctx, icechunk.AtBranch("main"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := icechunksrc.Open(ctx, sess, "biomass/5x")
	if err != nil {
		t.Fatal(err)
	}
	got, err := geozarr.Open(ctx, geozarr.StoreSource(served{t, s, "main"}), "biomass/5x")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"time", "agb"} {
		a, err := want.Variable(v).Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, err := got.Variable(v).Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v == "time" {
			x, err1 := a.Values.Times()
			y, err2 := b.Values.Times()
			if err1 != nil || err2 != nil || !slices.Equal(x, y) || y[1].Year() != 2025 {
				t.Errorf("times %v, %v; want %v, %v", y, err2, x, err1)
			}
		} else if !slices.Equal(a.Values.Data, b.Values.Data) {
			t.Errorf("%s: %v, want %v", v, b.Values.Data, a.Values.Data)
		}
	}
}

func TestHeadersAndErrors(t *testing.T) {
	s := testService(t)
	id, err := s.Repo.LookupBranch(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	// The length of what GET sends, not of what is stored.
	for _, key := range []string{"zarr.json", "biomass/5x/time/zarr.json", "biomass/5x/agb/c/0/0/0"} {
		get, head := do(t, s, "GET", "/zarr/main/"+key, ""), do(t, s, "HEAD", "/zarr/main/"+key, "")
		if head.Status != 200 || head.Body != nil || head.Header["content-length"] != strconv.Itoa(len(get.Body)) {
			t.Errorf("HEAD %s: %d %v, want length %d", key, head.Status, head.Header, len(get.Body))
		}
	}
	for ref, want := range map[string]string{"main": "no-store", id.String(): "public, max-age=31536000, immutable"} {
		for _, key := range []string{"zarr.json", "biomass/5x/agb/zarr.json", "biomass/5x/agb/c/0/0/0"} {
			r := do(t, s, "GET", "/zarr/"+ref+"/"+key, "")
			if r.Header["cache-control"] != want || r.Header["access-control-allow-origin"] != "*" {
				t.Errorf("%s of %s: %v", key, ref, r.Header)
			}
		}
	}
	if r := do(t, s, "GET", "/zarr/main/biomass/5x/agb/c/0/0/0", "bytes=0-3"); r.Status != 206 || len(r.Body) != 4 {
		t.Errorf("range: %d, %d bytes", r.Status, len(r.Body))
	}
	for path, want := range map[string]int{"/zarr/none/zarr.json": 404, "/zarr/main/none/zarr.json": 404, "/zarr/main/biomass/5x/agb/c/9/0/0": 404} {
		if r := do(t, s, "GET", path, ""); r.Status != want {
			t.Errorf("%s: %d, want %d", path, r.Status, want)
		}
	}
	if r := do(t, s, "PUT", "/array/biomass/5x/agb?branch=main", ""); r.Status < 400 {
		t.Errorf("a write was answered with %d", r.Status)
	}
}

// What RustGIS needs to add a level: the list, dates that it can read, and
// at most 4096 chunks and the cells that it holds.
func TestLiveLevelsFitRustGIS(t *testing.T) {
	if os.Getenv("CTREES_LIVE") == "" {
		t.Skip("set CTREES_LIVE=1 to read the CTrees repository on S3")
	}
	ctx := context.Background()
	repo, err := icechunk.Open(ctx, httpstore.NewS3(storage.S3Config{Bucket: Bucket, Prefix: Prefix, Region: Region, Anonymous: true}, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{Service: &serve.Service{Repo: repo}, Attributes: Attributes}
	root := parse(t, do(t, s, "GET", "/zarr/"+Snapshot+"/zarr.json", ""))
	if _, ok := root.Consolidated.Metadata["BRA.14_1"]; ok || root.Attributes["license"] != "CC-BY-4.0" {
		t.Errorf("the root is the stored one: %v", root.Attributes)
	}
	const browser, desktop = 32_000_000, 1_000_000_000
	for level, c := range map[string]struct{ browser, desktop bool }{
		"": {false, false}, "5x/": {false, false}, "25x/": {false, true}, "125x/": {true, true}, "625x/": {true, true},
	} {
		if d := root.Consolidated.Metadata["aboveground_biomass/"+level+"time"]; d.DataType != "int64" {
			t.Errorf("%stime is %v", level, d.DataType)
		}
		var a struct {
			Shape []int `json:"shape"`
			Grid  struct {
				Configuration struct {
					Chunks []int `json:"chunk_shape"`
				} `json:"configuration"`
			} `json:"chunk_grid"`
		}
		if err := json.Unmarshal(do(t, s, "GET", "/zarr/"+Snapshot+"/aboveground_biomass/"+level+"agb/zarr.json", "").Body, &a); err != nil {
			t.Fatal(err)
		}
		ch := a.Grid.Configuration.Chunks
		cells := a.Shape[1] * a.Shape[2]
		chunks := ((a.Shape[1] + ch[1] - 1) / ch[1]) * ((a.Shape[2] + ch[2] - 1) / ch[2])
		if got := chunks <= 4096 && cells <= browser; got != c.browser {
			t.Errorf("%sagb in the browser: %v (%d cells, %d chunks)", level, got, cells, chunks)
		}
		if got := chunks <= 4096 && cells <= desktop; got != c.desktop {
			t.Errorf("%sagb on the desktop: %v (%d cells, %d chunks)", level, got, cells, chunks)
		}
	}
	ds, err := geozarr.Open(ctx, geozarr.StoreSource(served{t, s, Snapshot}), "aboveground_biomass/625x")
	if err != nil {
		t.Fatal(err)
	}
	times, err := ds.Variable("time").Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	years, err := times.Values.Times()
	if err != nil || len(years) != 26 || years[0].Year() != 2000 || years[25].Year() != 2025 {
		t.Errorf("times %v, %v", years, err)
	}
}

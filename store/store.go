// Package store serves an Icechunk repository as a Zarr v3 store that
// RustGIS can open by its address.
//
// icechunk-go's serve package already answers /zarr/<ref>/<key> with the
// repository's Zarr keys. Two kinds of documents need changes before a program that
// knows nothing of Icechunk finds its way:
//
//   - A group's zarr.json lists every array and group below it, as
//     consolidated metadata. Over HTTP a reader cannot list a folder, so
//     without it RustGIS has to be told the path of each array. Icechunk does
//     not keep such a list up to date: the one in the root of CTrees'
//     repository names arrays that are gone.
//   - Arrays of numpy.datetime64 are described as what they hold, int64
//     counted from 1970, with CF units. RustGIS reads no other kind of date,
//     and needs the dates for its time slider.
//
// Chunks are passed on as they are stored.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"

	icechunk "github.com/solomonsealed/icechunk-go"
	"github.com/solomonsealed/icechunk-go/serve"
)

// Service is a serve.Service whose /zarr/ routes suit RustGIS.
type Service struct {
	*serve.Service
	// Attributes are added to the root group where it does not have them,
	// such as the title and license of the data.
	Attributes map[string]any
}

// Handle serves one request.
func (s *Service) Handle(ctx context.Context, r *serve.Request) *serve.Response {
	ref, key, ok := zarrKey(r.URL)
	if !ok {
		return s.Service.Handle(ctx, r)
	}
	document := key == "zarr.json" || strings.HasSuffix(key, "/zarr.json")
	if !document || (r.Method != "GET" && r.Method != "HEAD") {
		return fresh(s.Service.Handle(ctx, r))
	}
	// The whole document, for HEAD and Range too: its length changes.
	resp := s.Service.Handle(ctx, &serve.Request{Method: "GET", URL: r.URL})
	if resp.Status != 200 {
		return resp
	}
	body, err := s.document(ctx, ref, strings.TrimSuffix(strings.TrimSuffix(key, "zarr.json"), "/"), resp.Body)
	if err != nil {
		body, _ = json.Marshal(map[string]string{"error": err.Error()})
		return &serve.Response{Status: 500, Body: body, Header: map[string]string{
			"content-type": "application/json", "cache-control": "no-store", "access-control-allow-origin": "*",
		}}
	}
	resp.Body = body
	delete(resp.Header, "accept-ranges")
	if r.Method == "HEAD" {
		resp.Header["content-length"] = strconv.Itoa(len(body))
		resp.Body = nil
	}
	return fresh(resp)
}

// fresh keeps what a branch or tag gives out of caches: serve marks what it
// reads by snapshot id, which never changes.
func fresh(resp *serve.Response) *serve.Response {
	if _, ok := resp.Header["cache-control"]; !ok {
		resp.Header["cache-control"] = "no-store"
	}
	return resp
}

// zarrKey splits /zarr/<ref>/<key>, in which ref is one escaped segment.
func zarrKey(u *url.URL) (ref, key string, ok bool) {
	rest, ok := strings.CutPrefix(u.EscapedPath(), "/zarr/")
	if !ok {
		return "", "", false
	}
	ref, key, _ = strings.Cut(rest, "/")
	ref, err1 := url.PathUnescape(ref)
	key, err2 := url.PathUnescape(key)
	return ref, key, err1 == nil && err2 == nil
}

// document returns the document to serve for the node at path, given the
// stored one.
func (s *Service) document(ctx context.Context, ref, path string, stored []byte) ([]byte, error) {
	var node struct {
		Type string `json:"node_type"`
	}
	if err := json.Unmarshal(stored, &node); err != nil {
		return nil, err
	}
	if node.Type != "group" {
		return datesAsIntegers(stored)
	}
	sess, err := s.Repo.ReadonlySession(ctx, icechunk.AtRef(ref))
	if err != nil {
		return nil, err
	}
	nodes, err := sess.Nodes()
	if err != nil {
		return nil, err
	}
	below := "/"
	if path != "" {
		below = "/" + path + "/"
	}
	list := map[string]json.RawMessage{}
	for _, n := range nodes {
		name, ok := strings.CutPrefix(n.Path, below)
		if !ok || name == "" {
			continue
		}
		if list[name], err = datesAsIntegers(n.ZarrMetadata); err != nil {
			return nil, fmt.Errorf("%s: %w", n.Path, err)
		}
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(stored, &doc); err != nil {
		return nil, err
	}
	if path == "" {
		attrs := maps.Clone(s.Attributes)
		if attrs == nil {
			attrs = map[string]any{}
		}
		if kept := doc["attributes"]; kept != nil {
			if err := json.Unmarshal(kept, &attrs); err != nil { // over those of s
				return nil, err
			}
		}
		if doc["attributes"], err = json.Marshal(attrs); err != nil {
			return nil, err
		}
	}
	doc["consolidated_metadata"], err = json.Marshal(map[string]any{"kind": "inline", "must_understand": false, "metadata": list})
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// cfUnits are the CF names of NumPy's units of a fixed length.
var cfUnits = map[string]string{
	"D": "days", "h": "hours", "m": "minutes", "s": "seconds",
	"ms": "milliseconds", "us": "microseconds", "ns": "nanoseconds",
}

// datesAsIntegers returns the document of a numpy.datetime64 array as one of
// int64 with CF units, which its chunks fit without a change, and any other
// document as it is.
func datesAsIntegers(stored []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(stored, &doc); err != nil {
		return nil, err
	}
	var dt struct {
		Name          string `json:"name"`
		Configuration struct {
			Unit  string `json:"unit"`
			Scale int    `json:"scale_factor"`
		} `json:"configuration"`
	}
	// Most data types are a plain string, which is not an error here.
	if json.Unmarshal(doc["data_type"], &dt) != nil || dt.Name != "numpy.datetime64" {
		return stored, nil
	}
	units, ok := cfUnits[dt.Configuration.Unit]
	if !ok || dt.Configuration.Scale != 1 {
		return stored, nil
	}
	var attrs map[string]any
	if a := doc["attributes"]; a != nil {
		if err := json.Unmarshal(a, &attrs); err != nil {
			return nil, err
		}
	}
	if attrs == nil {
		attrs = map[string]any{}
	}
	attrs["units"] = units + " since 1970-01-01"
	attrs["calendar"] = "proleptic_gregorian"
	a, err := json.Marshal(attrs)
	if err != nil {
		return nil, err
	}
	doc["attributes"], doc["data_type"] = a, json.RawMessage(`"int64"`)
	return json.Marshal(doc)
}

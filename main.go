//go:build !js

// Command icechunk-go-example serves CTrees' global biomass, read from its
// public Icechunk repository on S3 with icechunk-go, as a Zarr store for
// RustGIS on this computer:
//
//	go run .
//
// worker.go is the same store as a Cloudflare Worker, with a map.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	icechunk "github.com/solomonsealed/icechunk-go"
	"github.com/solomonsealed/icechunk-go/serve"
	"github.com/solomonsealed/icechunk-go/storage"
	"github.com/solomonsealed/icechunk-go/storage/httpstore"

	"github.com/solomonsealed/icechunk-go-example/store"
)

func main() {
	log.SetFlags(0)
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	ref := flag.String("ref", store.Snapshot, "branch, tag or snapshot id to serve")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	svc, err := open(ctx, *ref)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *addr, Handler: handler(svc), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	log.Printf("http://%s/zarr/%s", *addr, strings.ReplaceAll(*ref, "/", "%2F"))
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// open opens CTrees' repository and checks that it has ref.
func open(ctx context.Context, ref string) (*store.Service, error) {
	st := httpstore.NewS3(storage.S3Config{
		Bucket: store.Bucket, Prefix: store.Prefix, Region: store.Region, Anonymous: true,
	}, &httpstore.Options{NotFoundStatus: []int{403}}) // S3's answer if a key is missing and listing is not allowed
	repo, err := icechunk.Open(ctx, st, &icechunk.Options{
		Attribution: icechunk.Attribution{Client: "icechunk-go-example"},
	})
	if err != nil {
		return nil, err
	}
	if _, err := repo.ReadonlySession(ctx, icechunk.AtRef(ref)); err != nil {
		return nil, err
	}
	return &store.Service{
		Service:    &serve.Service{Repo: repo, DefaultRef: ref},
		Attributes: store.Attributes,
	}, nil
}

// handler adapts svc to net/http. Nothing can be written through it, so it
// does not read bodies.
func handler(svc *store.Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := svc.Handle(r.Context(), &serve.Request{
			Method: r.Method, URL: r.URL, Header: map[string]string{"range": r.Header.Get("Range")},
		})
		for k, v := range resp.Header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(resp.Status)
		w.Write(resp.Body)
	})
}

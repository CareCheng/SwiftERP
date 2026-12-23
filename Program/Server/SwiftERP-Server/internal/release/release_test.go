package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedRouteAndPackage(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := gzip.NewWriter(&archive)
	pack := tar.NewWriter(writer)
	body := []byte("verified testing package")
	if err := pack.WriteHeader(&tar.Header{Name: "./swifterp", Size: int64(len(body)), Mode: 0700}); err != nil {
		t.Fatal(err)
	}
	if _, err := pack.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := pack.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	checksum := sha256.Sum256(archive.Bytes())
	assets := map[string]Asset{"linux-amd64": {hex.EncodeToString(checksum[:]), int64(archive.Len())}}
	bridge := Manifest{Identity: Identity{"v1.2.0", 12}, Format: 1, MinLauncher: 1,
		Sources: []Source{{MinSchema: 6, MaxSchema: 12}}, Assets: assets}
	target := Manifest{Identity: Identity{"v1.4.0", 18}, Format: 1, MinLauncher: 1,
		Sources: []Source{{MinSchema: 6, MaxSchema: 11, Via: bridge.Version}, {MinSchema: 12, MaxSchema: 18}}, Assets: assets}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rc/client-updates.json":
			json.NewEncoder(w).Encode(map[string]string{"version": target.Version, "notes": "test release"})
		case "/versions/v1.2.0/server-update.json", "/versions/v1.4.0/server-update.json":
			m := bridge
			if r.URL.Path == "/versions/v1.4.0/server-update.json" {
				m = target
			}
			data, _ := json.Marshal(m)
			json.NewEncoder(w).Encode(Envelope{data, ed25519.Sign(key, data)})
		case "/v1.4.0/SwiftERP-server-linux-amd64.tar.gz":
			w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	feed := &Feed{key: pub, web: server.URL, index: server.URL, client: server.Client()}
	ctx := context.Background()
	latest, err := feed.Latest(ctx, "rc")
	if err != nil || latest.Tag != target.Version || latest.Notes != "test release" {
		t.Fatalf("unexpected candidate index %v, %v", latest, err)
	}
	stops, err := Route(ctx, Identity{"v1.0.0", 6}, target.Version, "linux-amd64", feed.Manifest)
	if err != nil || len(stops) != 2 || stops[0].Version != bridge.Version {
		t.Fatalf("unexpected bridge route %v, %v", stops, err)
	}
	stops, err = Route(ctx, bridge.Identity, target.Version, "linux-amd64", feed.Manifest)
	if err != nil || len(stops) != 1 {
		t.Fatalf("unexpected direct route %v, %v", stops, err)
	}
	binary := filepath.Join(t.TempDir(), "swifterp")
	if err := feed.Download(ctx, target, "linux-amd64", binary); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); !bytes.Equal(got, body) {
		t.Fatal("unexpected downloaded file")
	}
	assets["linux-amd64"] = Asset{fmt.Sprintf("%064d", 0), int64(archive.Len())}
	if err := feed.Download(ctx, target, "linux-amd64", binary+"-bad"); err == nil {
		t.Fatal("accepted modified digest")
	}
	other, _, _ := ed25519.GenerateKey(nil)
	feed.key = other
	if _, err := feed.Manifest(ctx, target.Version); err == nil {
		t.Fatal("accepted untrusted manifest")
	}
}

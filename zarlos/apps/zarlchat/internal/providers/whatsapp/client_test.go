package whatsapp_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

func TestConstructionAndCloseDoNotOpenProfile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unopened")
	c := whatsapp.New(t.Context(), dir)
	if c.Snapshot().Connected {
		t.Fatal("connected on construction")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("profile created without consent")
	}
	if err := c.Connect(t.Context()); err == nil {
		t.Fatal("connect after close")
	}
}
func TestRefusesInsecureProfileWithoutNetwork(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "public")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	c := whatsapp.New(t.Context(), dir)
	defer c.Close()
	if err := c.Connect(t.Context()); err == nil {
		t.Fatal("accepted public profile")
	}
	if c.Snapshot().Busy {
		t.Fatal("failed connection retained busy state")
	}
	if _, err := os.Stat(filepath.Join(dir, "session.db")); !os.IsNotExist(err) {
		t.Fatal("session created")
	}
}
func TestBoundedImageDecode(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 20, 10))); err != nil {
		t.Fatal(err)
	}
	img, err := whatsapp.Decode(b.Bytes())
	if err != nil || img.Bounds().Dx() != 20 {
		t.Fatal("valid PNG", err)
	}
	if _, err := whatsapp.Decode([]byte("not an image")); err == nil {
		t.Fatal("invalid accepted")
	}
	if _, err := whatsapp.Decode(make([]byte, (12<<20)+1)); err == nil {
		t.Fatal("oversized accepted")
	}
	b.Reset()
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8193, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := whatsapp.Decode(b.Bytes()); err == nil {
		t.Fatal("oversized dimensions accepted")
	}
}

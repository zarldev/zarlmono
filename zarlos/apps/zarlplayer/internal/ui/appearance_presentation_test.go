package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestThemePickerCancelRestoresStatusAndPalette(t *testing.T) {
	d := verificationDriver(t, &verificationService{
		driverService: driverService{playback: music.Playback{Ready: true}},
		result:        music.Result{Value: music.CollectionDetails{}},
		err:           music.ProblemError{Problem: music.Problem{Status: "library retrieval failed"}},
	})
	d.has("library retrieval failed")
	before := d.model.View().Content
	d.key("ctrl+t")
	d.has("theme")
	d.key("down")
	d.key("esc")
	if after := d.model.View().Content; after != before {
		t.Fatalf("cancel did not restore library status and palette:\nbefore: %q\nafter: %q", before, after)
	}
}

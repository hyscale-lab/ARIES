package openclaw

import (
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

func TestVoiceFrontendImageIsStablePerBaseAndRelease(t *testing.T) {
	first, err := VoiceFrontendImage(testOpenClawImage, "2.2.0")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := VoiceFrontendImage(testOpenClawImage, "2.2.0")
	otherBase, _ := VoiceFrontendImage("ghcr.io/openclaw/openclaw:2026.7.2", "2.2.0")
	otherRelease, _ := VoiceFrontendImage(testOpenClawImage, "2.2.1")
	if first != again || first == otherBase || first == otherRelease {
		t.Fatalf("derived tags: %q %q %q %q", first, again, otherBase, otherRelease)
	}
	if !strings.HasPrefix(first, voiceFrontendImageRepo+":qaa2.2.0-") || !strings.HasSuffix(first, "-2026.7.1") {
		t.Fatalf("derived tag = %q", first)
	}
	if err := containerimage.ValidatePinnedTagOnly(first); err != nil {
		t.Fatalf("derived tag %q is not pinned: %v", first, err)
	}
	for _, bad := range [][2]string{{"ghcr.io/openclaw/openclaw", "2.2.0"}, {"ghcr.io/openclaw/openclaw:latest", "2.2.0"}, {testOpenClawImage, ""}, {testOpenClawImage, "latest"}} {
		if image, err := VoiceFrontendImage(bad[0], bad[1]); err == nil {
			t.Fatalf("VoiceFrontendImage(%q, %q) = %q", bad[0], bad[1], image)
		}
	}
}

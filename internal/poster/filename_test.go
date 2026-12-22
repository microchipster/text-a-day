package poster

import "testing"

func TestShortImageFilename(t *testing.T) {
	got := shortImageFilename("https://example.com/very/long/"+string(make([]byte, 500))+".jpg", "image/jpeg; charset=binary")
	if len(got) > 32 || got[:6] != "image-" || got[len(got)-4:] != ".jpg" {
		t.Fatalf("unexpected filename %q", got)
	}
	if got2 := shortImageFilename("https://example.com/a.png", "image/png"); got2[len(got2)-4:] != ".png" {
		t.Fatalf("unexpected png filename %q", got2)
	}
}

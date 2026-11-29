package browser

import (
	"strings"
	"testing"
)

func TestConcatListHoldsEachFrameUntilTheNext(t *testing.T) {
	frames := []recFrame{{path: "/x/0.jpg", at: 10}, {path: "/x/1.jpg", at: 10.5}, {path: "/x/2.jpg", at: 12}}
	list, total := concatList(frames, 13)
	want := "ffconcat version 1.0\nfile '0.jpg'\nduration 0.500000\nfile '1.jpg'\nduration 1.500000\nfile '2.jpg'\nduration 1.000000\nfile '2.jpg'\n"
	if list != want {
		t.Fatalf("list:\n%s\nwant:\n%s", list, want)
	}
	if total != 3 {
		t.Fatalf("total = %v, want 3", total)
	}
}

func TestConcatListNeverGoesBackInTime(t *testing.T) {
	frames := []recFrame{{path: "a.jpg", at: 5}, {path: "b.jpg", at: 4}}
	list, _ := concatList(frames, 4)
	if strings.Contains(list, "duration -") {
		t.Fatalf("negative duration in:\n%s", list)
	}
}

func TestFFmpegArgsFitsEveryFrameToEvenSides(t *testing.T) {
	args := strings.Join(ffmpegArgs("l.txt", "out.mp4", 30, 1281, 721), " ")
	for _, want := range []string{"scale=1280:720", "pad=1280:720", "libx264", "yuv420p", "fps=30"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if gif := strings.Join(ffmpegArgs("l.txt", "o.gif", 30, 0, 0), " "); !strings.Contains(gif, "palettegen") || !strings.Contains(gif, "fps=15") {
		t.Errorf("gif args: %s", gif)
	}
}

package torrentstream

import "testing"

func TestSelectLargestPlayableVideo(t *testing.T) {
	files := []FileInfo{
		{Index: 0, Path: "readme.txt", Length: 12},
		{Index: 1, Path: "sample.mp4", Length: 100},
		{Index: 2, Path: "episode-b.mkv", Length: 400},
		{Index: 3, Path: "episode-a.mkv", Length: 400},
		{Index: 4, Path: "cover.jpg", Length: 9000},
	}
	got, ok := SelectPlayableFile(files, -1)
	if !ok {
		t.Fatal("expected a video file")
	}
	if got.Index != 2 && got.Index != 3 {
		t.Fatalf("selected %+v", got)
	}
	if got.Length != 400 {
		t.Fatalf("length %d", got.Length)
	}
}

func TestSelectRequestedPlayableFile(t *testing.T) {
	files := []FileInfo{
		{Index: 0, Path: "a.mp4", Length: 10},
		{Index: 1, Path: "b.mp4", Length: 20},
	}
	got, ok := SelectPlayableFile(files, 0)
	if !ok || got.Index != 0 {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
	if _, ok := SelectPlayableFile(files, 9); ok {
		t.Fatal("missing index should fail")
	}
}

func TestPlayableVideoExtensions(t *testing.T) {
	if !IsPlayableVideo("dir/Clip.MKV") {
		t.Fatal("mkv should be playable")
	}
	if IsPlayableVideo("notes.txt") {
		t.Fatal("txt should not be playable")
	}
}

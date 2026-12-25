package downloader

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"twitter-downloader/internal/gifconv"
	"twitter-downloader/internal/twitter"
)

func TestBuildFilename(t *testing.T) {
	got := BuildFilename(Request{
		AuthorHandle: "@SpaceX",
		TweetID:      "2121602376532742611",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		Container:    "mp4",
		QualityTag:   "1080p",
	})
	if got != "SpaceX_2121602376532742611_1_1080p.mp4" {
		t.Fatalf("BuildFilename video = %q", got)
	}

	gifGot := BuildFilename(Request{
		AuthorHandle: "NASA",
		TweetID:      "12345",
		MediaIndex:   1,
		MediaType:    twitter.MediaGIF,
		Container:    "mp4",
		ConvertToGIF: true,
	})
	if gifGot != "NASA_12345_1.gif" {
		t.Fatalf("BuildFilename gif = %q", gifGot)
	}

	gifMP4Got := BuildFilename(Request{
		AuthorHandle: "NASA",
		TweetID:      "12345",
		MediaIndex:   1,
		MediaType:    twitter.MediaGIF,
		Container:    "mp4",
		ConvertToGIF: false,
	})
	if gifMP4Got != "NASA_12345_1_gif.mp4" {
		t.Fatalf("BuildFilename gif mp4 = %q", gifMP4Got)
	}
}

func TestManagerConcurrentDownloadsAndDedupe(t *testing.T) {
	payload := bytes.Repeat([]byte("MP4DATA!"), 16*1024) // 128 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	var mu sync.Mutex
	doneCh := make(chan Snapshot, 4)
	doneSet := map[string]bool{}

	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithConcurrency(2),
		WithOnUpdate(func(snap Snapshot) {
			if snap.Status == StatusDone || snap.Status == StatusFailed {
				mu.Lock()
				if !doneSet[snap.ID] {
					doneSet[snap.ID] = true
					doneCh <- snap
				}
				mu.Unlock()
			}
		}),
	)
	defer mgr.Close()

	req := Request{
		TweetID:      "999999",
		AuthorHandle: "tester",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/video.mp4",
		Container:    "mp4",
		QualityTag:   "720p",
		OutputDir:    dir,
	}

	// Enqueue first download and wait, then enqueue duplicate to verify collision-safe naming.
	s1 := mgr.Enqueue(req)
	res1 := waitSnap(t, doneCh, 5*time.Second)
	if res1.ID != s1.ID || res1.Status != StatusDone {
		t.Fatalf("first download failed: %+v", res1)
	}
	gotBytes, err := os.ReadFile(res1.FilePath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(gotBytes))
	}

	s2 := mgr.Enqueue(req)
	res2 := waitSnap(t, doneCh, 5*time.Second)
	if res2.ID != s2.ID || res2.Status != StatusDone {
		t.Fatalf("second download failed: %+v", res2)
	}
	if res2.FilePath == res1.FilePath {
		t.Fatalf("duplicate download overwrote existing file: %s", res2.FilePath)
	}
}

func TestManagerCancelAndRetry(t *testing.T) {
	var attempt atomic.Int32
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempt.Add(1)
		if n == 1 {
			w.Header().Set("Content-Type", "video/mp4")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case started <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("complete-video-bytes"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	updates := make(chan Snapshot, 32)
	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithOnUpdate(func(s Snapshot) {
			select {
			case updates <- s:
			default:
			}
		}),
	)
	defer mgr.Close()

	snap := mgr.Enqueue(Request{
		TweetID:      "555",
		AuthorHandle: "user",
		MediaIndex:   1,
		MediaType:    twitter.MediaVideo,
		MediaURL:     srv.URL + "/slow.mp4",
		Container:    "mp4",
		OutputDir:    dir,
	})

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first download attempt")
	}

	if !mgr.Cancel(snap.ID) {
		t.Fatal("expected Cancel to return true")
	}

	// Wait briefly for worker cancellation cleanup.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(snap.FilePath + ".part"); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !mgr.Retry(snap.ID) {
		t.Fatal("expected Retry to return true after cancel")
	}

	timeout := time.After(5 * time.Second)
	for {
		select {
		case u := <-updates:
			if u.ID == snap.ID && u.Status == StatusDone {
				data, err := os.ReadFile(u.FilePath)
				if err != nil || string(data) != "complete-video-bytes" {
					t.Fatalf("unexpected retried file: err=%v data=%q", err, string(data))
				}
				return
			}
		case <-timeout:
			t.Fatalf("timed out waiting for retry completion, snapshots=%+v", mgr.Snapshots())
		}
	}
}

type fakeGIFConverter struct {
	called atomic.Bool
}

func (f *fakeGIFConverter) Available() bool { return true }
func (f *fakeGIFConverter) Convert(_ context.Context, inputMP4, outputGIF string, _ gifconv.Preset) error {
	f.called.Store(true)
	if _, err := os.Stat(inputMP4); err != nil {
		return err
	}
	return os.WriteFile(outputGIF, []byte("GIF89a-fake"), 0o644)
}

func TestManagerGIFConversionStage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-mp4-stream"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	fakeConv := &fakeGIFConverter{}
	doneCh := make(chan Snapshot, 4)
	sawConverting := atomic.Bool{}

	mgr := NewManager(
		WithAllowInsecureHTTP(true),
		WithGIFConverter(fakeConv),
		WithOnUpdate(func(s Snapshot) {
			if s.Status == StatusConverting {
				sawConverting.Store(true)
			}
			if s.Status == StatusDone || s.Status == StatusFailed {
				doneCh <- s
			}
		}),
	)
	defer mgr.Close()

	mgr.Enqueue(Request{
		TweetID:      "777",
		AuthorHandle: "gifmaker",
		MediaIndex:   1,
		MediaType:    twitter.MediaGIF,
		MediaURL:     srv.URL + "/clip.mp4",
		Container:    "mp4",
		OutputDir:    dir,
		ConvertToGIF: true,
		GIFPreset:    gifconv.PresetBalanced,
	})

	res := waitSnap(t, doneCh, 5*time.Second)
	if res.Status != StatusDone {
		t.Fatalf("GIF download/convert failed: %+v", res)
	}
	if !fakeConv.called.Load() || !sawConverting.Load() {
		t.Fatalf("expected GIF conversion stage to run: called=%v sawConverting=%v", fakeConv.called.Load(), sawConverting.Load())
	}
	if filepath.Ext(res.FilePath) != ".gif" {
		t.Fatalf("expected .gif output, got %s", res.FilePath)
	}
	if _, err := os.Stat(res.FilePath + ".source.mp4"); !os.IsNotExist(err) {
		t.Fatalf("temporary source mp4 was not cleaned up")
	}
}

func waitSnap(t *testing.T, ch <-chan Snapshot, d time.Duration) Snapshot {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(d):
		t.Fatal("timed out waiting for download snapshot")
		return Snapshot{}
	}
}

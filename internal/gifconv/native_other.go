//go:build !windows && !darwin && !android

package gifconv

import "os/exec"

// On Linux, ui/video.NewReader relies on GStreamer; check gst-inspect-1.0 or fall back to ffmpeg.
func nativeDecoderSupported() bool {
	_, err := exec.LookPath("gst-inspect-1.0")
	return err == nil
}

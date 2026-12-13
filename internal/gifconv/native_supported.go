//go:build windows || darwin

package gifconv

// Windows Media Foundation (mfreadwrite.dll) and macOS AVFoundation are built into the OS,
// so native MP4-to-GIF transcoding works out of the box with zero external dependencies.
func nativeDecoderSupported() bool { return true }

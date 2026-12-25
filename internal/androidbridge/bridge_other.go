//go:build !android

package androidbridge

import (
	"context"
	"errors"
)

// Available reports whether the Android native bridge is active in this binary.
func Available() bool { return false }

func OnSharedText(func(string)) func() { return func() {} }

func ConsumePendingShare(context.Context) (string, error) { return "", errors.ErrUnsupported }

func SaveToGallery(context.Context, string, string, string) (GalleryResult, error) {
	return GalleryResult{}, errors.ErrUnsupported
}

func OpenMedia(context.Context, string, string, string) error { return errors.ErrUnsupported }

func ExtractFrames(context.Context, string, string, int, int, int) (FrameExtractResult, error) {
	return FrameExtractResult{}, errors.ErrUnsupported
}

func HasXCookies(context.Context) (bool, error) { return false, errors.ErrUnsupported }

func SetXCookies(context.Context, string, string) error { return errors.ErrUnsupported }

func ClearXCookies(context.Context) error { return errors.ErrUnsupported }

func SetWebViewProxy(context.Context, string) error { return errors.ErrUnsupported }

func WorkerLoad(context.Context, string, string, string) error { return errors.ErrUnsupported }

func WorkerEval(context.Context, string, string) (string, error) { return "", errors.ErrUnsupported }

func WorkerURL(context.Context, string) (string, error) { return "", errors.ErrUnsupported }

func WorkerDestroy(context.Context, string) error { return errors.ErrUnsupported }

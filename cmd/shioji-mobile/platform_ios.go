package main

/*
#cgo LDFLAGS: -framework UIKit -framework ImageIO -framework CoreGraphics -framework Foundation
#include <stdlib.h>
int shiojiIsTablet(void);
int shiojiIsSimulator(void);
unsigned char *shiojiImageThumbnail(const char *path, int *width, int *height);
*/
import "C"

import (
	"errors"
	"image"
	"os"
	"unsafe"

	"github.com/egoist/mygo/ui"
)

type mobileAppUpdate struct{}

func (a *mobileApp) appUpdateRow() {}

func isTablet() bool    { return C.shiojiIsTablet() != 0 }
func isSimulator() bool { return C.shiojiIsSimulator() != 0 }

func readMobileThumbnail(path string) (*ui.Bitmap, error) {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	var width, height C.int
	pixels := C.shiojiImageThumbnail(name, &width, &height)
	if pixels == nil {
		return nil, errors.New("无法读取图片")
	}
	defer C.free(unsafe.Pointer(pixels))
	return ui.NewBitmap(&image.RGBA{
		Pix: C.GoBytes(unsafe.Pointer(pixels), width*height*4), Stride: int(width) * 4,
		Rect: image.Rect(0, 0, int(width), int(height)),
	}), nil
}

func mobileHostname() string {
	if isTablet() {
		return "shioji-ipad"
	}
	return "shioji-iphone"
}
func preparePlatform(*mobileApp) {}
func supportsSplit() bool        { return isTablet() }

func previewArgument() string {
	if isSimulator() && len(os.Args) > 1 {
		return os.Args[1]
	}
	return ""
}

func mobileDeviceLabel() string {
	if isTablet() {
		return "Shioji iPad"
	}
	return "Shioji iPhone"
}
func addPlatformIcons(map[string]any) {}

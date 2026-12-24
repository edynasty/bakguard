//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa

#import <Cocoa/Cocoa.h>
#include <stdlib.h>

static void setDockIconPNG(const void *bytes, int length) {
	if (bytes == NULL || length <= 0) {
		return;
	}
	NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)length];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (NSApp == nil) {
			return;
		}
		NSImage *img = [[NSImage alloc] initWithData:data];
		if (img != nil) {
			[NSApp setApplicationIconImage:img];
		}
	});
}
*/
import "C"
import "unsafe"

func setPlatformDockIcon(pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	C.setDockIconPNG(unsafe.Pointer(&pngBytes[0]), C.int(len(pngBytes)))
}

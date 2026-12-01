package main

import (
	"encoding/binary"
	"errors"
)

// iconImage returns the image of an icon file that suits size pixels best:
// the smallest that is at least that large, or else the largest. Windows
// draws a tray icon from one image, so the tray program picks it itself.
func iconImage(file []byte, size int) ([]byte, error) {
	if len(file) < 6 || binary.LittleEndian.Uint16(file[2:]) != 1 {
		return nil, errors.New("not an icon file")
	}
	count := int(binary.LittleEndian.Uint16(file[4:]))
	if count == 0 || len(file) < 6+16*count {
		return nil, errors.New("the icon file holds no images")
	}
	best, bestWidth := -1, 0
	for i := range count {
		entry := file[6+16*i:]
		// A width of 0 stands for 256 pixels.
		width := int(entry[0])
		if width == 0 {
			width = 256
		}
		fits, bestFits := width >= size, bestWidth >= size
		if best < 0 || fits && (!bestFits || width < bestWidth) || !fits && !bestFits && width > bestWidth {
			best, bestWidth = i, width
		}
	}
	entry := file[6+16*best:]
	length := int(binary.LittleEndian.Uint32(entry[8:]))
	offset := int(binary.LittleEndian.Uint32(entry[12:]))
	if offset < 0 || length <= 0 || offset > len(file) || length > len(file)-offset {
		return nil, errors.New("the icon file is cut short")
	}
	return file[offset : offset+length], nil
}

package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// iconFile builds an icon file whose image for each width is that many
// bytes of the width itself, so the test sees which one was picked.
func iconFile(widths ...int) []byte {
	var header, images bytes.Buffer
	_ = binary.Write(&header, binary.LittleEndian, []uint16{0, 1, uint16(len(widths))}) //nolint:gosec // a few test images
	offset := 6 + 16*len(widths)
	for _, width := range widths {
		start := images.Len()
		images.Write(bytes.Repeat([]byte{byte(width)}, width)) //nolint:gosec // a few test images
		_ = binary.Write(&header, binary.LittleEndian, struct {
			Width, Height, Colors, Reserved uint8
			Planes, Bits                    uint16
			Length, Offset                  uint32
		}{uint8(width), uint8(width), 0, 0, 1, 32, uint32(width), uint32(offset + start)}) //nolint:gosec // a few test images
	}
	return append(header.Bytes(), images.Bytes()...)
}

func TestIconImagePicksTheBestSize(t *testing.T) {
	file := iconFile(32, 16, 48, 24)
	for size, want := range map[int]int{16: 16, 10: 16, 20: 24, 24: 24, 25: 32, 40: 48, 64: 48} {
		got, err := iconImage(file, size)
		if err != nil || len(got) != want || got[0] != byte(want) { //nolint:gosec // a few test images
			t.Errorf("iconImage(%d) = %d bytes, %v, want the %d pixel image", size, len(got), err, want)
		}
	}
}

func TestIconImageRefusesBrokenFiles(t *testing.T) {
	good := iconFile(16)
	for name, file := range map[string][]byte{
		"empty":       nil,
		"not an icon": append([]byte{0, 0, 2, 0}, good[4:]...),
		"no images":   {0, 0, 1, 0, 0, 0},
		"short list":  good[:10],
		"cut short":   good[:len(good)-1],
	} {
		if _, err := iconImage(file, 16); err == nil {
			t.Errorf("iconImage() of a file that is %s gave no error", name)
		}
	}
}

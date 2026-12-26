package media

type activeArea struct {
	top, left, bottom, right int
	present, valid           bool
}

func (t *tiff) dngActiveArea(typ uint16, count uint32, value []byte, previous activeArea) activeArea {
	area := activeArea{present: true}
	if previous.present || count != 4 || (typ != 3 && typ != 4) {
		return area
	}
	var data [16]byte
	size := 8
	if typ == 4 {
		size = 16
	}
	if _, err := t.reader.ReadAt(data[:size], int64(t.order.Uint32(value))); err != nil {
		return area
	}
	var coordinates [4]int
	for i := range coordinates {
		if typ == 3 {
			coordinates[i] = int(t.order.Uint16(data[2*i:]))
		} else {
			coordinate := t.order.Uint32(data[4*i:])
			if coordinate > 20000 {
				return area
			}
			coordinates[i] = int(coordinate)
		}
	}
	return activeArea{top: coordinates[0], left: coordinates[1], bottom: coordinates[2], right: coordinates[3], present: true, valid: true}
}

func (t *tiff) dngReference() (geometry, error) {
	if !t.dng || t.badOrientation || len(t.rawFrames) != 1 {
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	// The RAW engine represents camera orientation as a rotation. Fail closed
	// on mirrored DNG frames until their decoder behavior is verified.
	switch t.meta.Orientation {
	case 1, 3, 6, 8:
	default:
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	frame := t.rawFrames[0]
	if !frame.storage.valid() || (frame.compression != 1 && frame.compression != 7) ||
		!frame.hasCrop || frame.badCrop || frame.badOrigin || !frame.crop.valid() {
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	active := frame.storage
	if area := frame.activeArea; area.present {
		if !area.valid || area.top >= area.bottom || area.left >= area.right ||
			area.right > frame.storage.width || area.bottom > frame.storage.height {
			return geometry{}, ErrRAWDimensionsUnavailable
		}
		active = geometry{area.right - area.left, area.bottom - area.top}
	}
	if frame.origin.width < 0 || frame.origin.height < 0 ||
		frame.crop.width > active.width-frame.origin.width || frame.crop.height > active.height-frame.origin.height {
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	return frame.crop, nil
}

package font

import (
	"encoding/binary"
	"slices"
	"strconv"
	"strings"
)

// OpenType OS/2 Unicode range assignments; supplementary characters also set bit 57.
const unicodeRangeSpec = "0:0-7f 1:80-ff 2:100-17f 3:180-24f 4:250-2af 4:1d00-1d7f 4:1d80-1dbf 5:2b0-2ff 5:a700-a71f 6:300-36f 6:1dc0-1dff 7:370-3ff 8:2c80-2cff 9:400-4ff 9:500-52f 9:2de0-2dff 9:a640-a69f 10:530-58f 11:590-5ff 12:a500-a63f 13:600-6ff 13:750-77f 14:7c0-7ff 15:900-97f 16:980-9ff 17:a00-a7f 18:a80-aff 19:b00-b7f 20:b80-bff 21:c00-c7f 22:c80-cff 23:d00-d7f 24:e00-e7f 25:e80-eff 26:10a0-10ff 26:2d00-2d2f 27:1b00-1b7f 28:1100-11ff 29:1e00-1eff 29:2c60-2c7f 29:a720-a7ff 30:1f00-1fff 31:2000-206f 31:2e00-2e7f 32:2070-209f 33:20a0-20cf 34:20d0-20ff 35:2100-214f 36:2150-218f 37:2190-21ff 37:27f0-27ff 37:2900-297f 37:2b00-2bff 38:2200-22ff 38:2a00-2aff 38:27c0-27ef 38:2980-29ff 39:2300-23ff 40:2400-243f 41:2440-245f 42:2460-24ff 43:2500-257f 44:2580-259f 45:25a0-25ff 46:2600-26ff 47:2700-27bf 48:3000-303f 49:3040-309f 50:30a0-30ff 50:31f0-31ff 51:3100-312f 51:31a0-31bf 52:3130-318f 53:a840-a87f 54:3200-32ff 55:3300-33ff 56:ac00-d7af 58:10900-1091f 59:4e00-9fff 59:2e80-2eff 59:2f00-2fdf 59:2ff0-2fff 59:3400-4dbf 59:20000-2a6df 59:3190-319f 60:e000-f8ff 61:31c0-31ef 61:f900-faff 61:2f800-2fa1f 62:fb00-fb4f 63:fb50-fdff 64:fe20-fe2f 65:fe10-fe1f 65:fe30-fe4f 66:fe50-fe6f 67:fe70-feff 68:ff00-ffef 69:fff0-ffff 70:f00-fff 71:700-74f 72:780-7bf 73:d80-dff 74:1000-109f 75:1200-137f 75:1380-139f 75:2d80-2ddf 76:13a0-13ff 77:1400-167f 78:1680-169f 79:16a0-16ff 80:1780-17ff 80:19e0-19ff 81:1800-18af 82:2800-28ff 83:a000-a48f 83:a490-a4cf 84:1700-171f 84:1720-173f 84:1740-175f 84:1760-177f 85:10300-1032f 86:10330-1034f 87:10400-1044f 88:1d000-1d0ff 88:1d100-1d1ff 88:1d200-1d24f 89:1d400-1d7ff 90:f0000-ffffd 90:100000-10fffd 91:fe00-fe0f 91:e0100-e01ef 92:e0000-e007f 93:1900-194f 94:1950-197f 95:1980-19df 96:1a00-1a1f 97:2c00-2c5f 98:2d30-2d7f 99:4dc0-4dff 100:a800-a82f 101:10000-1007f 101:10080-100ff 101:10100-1013f 102:10140-1018f 103:10380-1039f 104:103a0-103df 105:10450-1047f 106:10480-104af 107:10800-1083f 108:10a00-10a5f 109:1d300-1d35f 110:12000-123ff 110:12400-1247f 111:1d360-1d37f 112:1b80-1bbf 113:1c00-1c4f 114:1c50-1c7f 115:a880-a8df 116:a900-a92f 117:a930-a95f 118:aa00-aa5f 119:10190-101cf 120:101d0-101ff 121:102a0-102df 121:10280-1029f 121:10920-1093f 122:1f030-1f09f 122:1f000-1f02f"

type codePageSignature struct {
	bit       uint
	character rune
	ascii     bool
	lineart   bool
	extra     rune
}

var codePageSignatures = []codePageSignature{
	{0, 0xde, true, false, 0},
	{1, 0x13d, true, false, 0},
	{58, 0x13d, true, true, 0},
	{2, 0x411, false, false, 0},
	{57, 0x411, false, true, 0x405},
	{49, 0x411, false, true, 0x255c},
	{3, 0x386, false, false, 0},
	{48, 0x386, false, true, 0xbd},
	{60, 0x386, false, true, 0x221a},
	{4, 0x130, true, false, 0},
	{56, 0x130, true, true, 0},
	{5, 0x5d0, false, false, 0},
	{53, 0x5d0, false, true, 0x221a},
	{6, 0x631, false, false, 0},
	{51, 0x631, false, false, 0x221a},
	{61, 0x631, false, true, 0},
	{7, 0x157, true, false, 0},
	{59, 0x157, true, true, 0},
	{8, 0x20ab, true, false, 0},
	{16, 0xe45, false, false, 0},
	{17, 0x30a8, false, false, 0},
	{18, 0x3105, false, false, 0},
	{19, 0x3131, false, false, 0},
	{20, 0x592e, false, false, 0},
	{21, 0xacf4, false, false, 0},
	{30, 0x2665, true, false, 0},
	{54, 0xfe, true, true, 0},
	{62, 0x255a, true, false, 0},
	{63, 0x255a, true, false, 0},
	{50, 0xc5, true, true, 0x221a},
	{52, 0xe9, true, true, 0x221a},
	{55, 0xf5, true, true, 0x221a},
	{29, 0x2030, true, false, 0x2211},
}

func (font *Font) updateCharacterRanges(points []rune) {
	os2 := font.tables["OS/2"]
	if len(os2) < 68 {
		return
	}

	first := uint16(0xffff)
	last := uint16(0xffff)

	var ranges [4]uint32

	if len(points) > 0 {
		first = uint16(min(points[0], 0xffff))
		last = uint16(min(points[len(points)-1], 0xffff))

		if points[len(points)-1] > 0xffff {
			ranges[1] |= 1 << 25
		}
	}

	for item := range strings.FieldsSeq(unicodeRangeSpec) {
		bitText, interval, _ := strings.Cut(item, ":")
		startText, endText, _ := strings.Cut(interval, "-")

		bit, _ := strconv.Atoi(bitText)
		start, _ := strconv.ParseInt(startText, 16, 32)

		end, _ := strconv.ParseInt(endText, 16, 32)
		index, _ := slices.BinarySearch(points, rune(start))

		if index < len(points) && points[index] <= rune(end) {
			ranges[bit/32] |= 1 << uint(bit%32)
		}
	}

	for index, value := range ranges {
		binary.BigEndian.PutUint32(os2[42+index*4:], value)
	}

	binary.BigEndian.PutUint16(os2[64:], first)
	binary.BigEndian.PutUint16(os2[66:], last)

	if len(os2) >= 86 && binary.BigEndian.Uint16(os2) >= 1 {
		pages := characterCodePages(points)

		binary.BigEndian.PutUint32(os2[78:], uint32(pages))
		binary.BigEndian.PutUint32(os2[82:], uint32(pages>>32))
	}
}

func characterCodePages(points []rune) uint64 {
	ascii := true

	for point := rune(0x20); point < 0x7e; point++ {
		_, exists := slices.BinarySearch(points, point)
		if !exists {
			ascii = false

			break
		}
	}

	_, lineart := slices.BinarySearch(points, rune(0x2524))
	result := uint64(0)

	for _, signature := range codePageSignatures {
		_, exists := slices.BinarySearch(points, signature.character)
		if !exists || (signature.ascii && !ascii) || (signature.lineart && !lineart) {
			continue
		}

		if signature.extra != 0 {
			_, exists = slices.BinarySearch(points, signature.extra)
			if !exists {
				continue
			}
		}

		result |= 1 << signature.bit
	}

	return result
}

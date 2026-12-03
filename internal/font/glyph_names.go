package font

import (
	"encoding/binary"
	"fmt"
	"strings"
)

const (
	cffStandardNames  = ".notdef space exclam quotedbl numbersign dollar percent ampersand quoteright parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W X Y Z bracketleft backslash bracketright asciicircum underscore quoteleft a b c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar braceright asciitilde exclamdown cent sterling fraction yen florin section currency quotesingle quotedblleft guillemotleft guilsinglleft guilsinglright fi fl endash dagger daggerdbl periodcentered paragraph bullet quotesinglbase quotedblbase quotedblright guillemotright ellipsis perthousand questiondown grave acute circumflex tilde macron breve dotaccent dieresis ring cedilla hungarumlaut ogonek caron emdash AE ordfeminine Lslash Oslash OE ordmasculine ae dotlessi lslash oslash oe germandbls onesuperior logicalnot mu trademark Eth onehalf plusminus Thorn onequarter divide brokenbar degree thorn threequarters twosuperior registered minus eth multiply threesuperior copyright Aacute Acircumflex Adieresis Agrave Aring Atilde Ccedilla Eacute Ecircumflex Edieresis Egrave Iacute Icircumflex Idieresis Igrave Ntilde Oacute Ocircumflex Odieresis Ograve Otilde Scaron Uacute Ucircumflex Udieresis Ugrave Yacute Ydieresis Zcaron aacute acircumflex adieresis agrave aring atilde ccedilla eacute ecircumflex edieresis egrave iacute icircumflex idieresis igrave ntilde oacute ocircumflex odieresis ograve otilde scaron uacute ucircumflex udieresis ugrave yacute ydieresis zcaron exclamsmall Hungarumlautsmall dollaroldstyle dollarsuperior ampersandsmall Acutesmall parenleftsuperior parenrightsuperior twodotenleader onedotenleader zerooldstyle oneoldstyle twooldstyle threeoldstyle fouroldstyle fiveoldstyle sixoldstyle sevenoldstyle eightoldstyle nineoldstyle commasuperior threequartersemdash periodsuperior questionsmall asuperior bsuperior centsuperior dsuperior esuperior isuperior lsuperior msuperior nsuperior osuperior rsuperior ssuperior tsuperior ff ffi ffl parenleftinferior parenrightinferior Circumflexsmall hyphensuperior Gravesmall Asmall Bsmall Csmall Dsmall Esmall Fsmall Gsmall Hsmall Ismall Jsmall Ksmall Lsmall Msmall Nsmall Osmall Psmall Qsmall Rsmall Ssmall Tsmall Usmall Vsmall Wsmall Xsmall Ysmall Zsmall colonmonetary onefitted rupiah Tildesmall exclamdownsmall centoldstyle Lslashsmall Scaronsmall Zcaronsmall Dieresissmall Brevesmall Caronsmall Dotaccentsmall Macronsmall figuredash hypheninferior Ogoneksmall Ringsmall Cedillasmall questiondownsmall oneeighth threeeighths fiveeighths seveneighths onethird twothirds zerosuperior foursuperior fivesuperior sixsuperior sevensuperior eightsuperior ninesuperior zeroinferior oneinferior twoinferior threeinferior fourinferior fiveinferior sixinferior seveninferior eightinferior nineinferior centinferior dollarinferior periodinferior commainferior Agravesmall Aacutesmall Acircumflexsmall Atildesmall Adieresissmall Aringsmall AEsmall Ccedillasmall Egravesmall Eacutesmall Ecircumflexsmall Edieresissmall Igravesmall Iacutesmall Icircumflexsmall Idieresissmall Ethsmall Ntildesmall Ogravesmall Oacutesmall Ocircumflexsmall Otildesmall Odieresissmall OEsmall Oslashsmall Ugravesmall Uacutesmall Ucircumflexsmall Udieresissmall Yacutesmall Thornsmall Ydieresissmall 001.000 001.001 001.002 001.003 Black Bold Book Light Medium Regular Roman Semibold"
	postStandardNames = ".notdef .null nonmarkingreturn space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W X Y Z bracketleft backslash bracketright asciicircum underscore grave a b c d e f g h i j k l m n o p q r s t u v w x y z braceleft bar braceright asciitilde Adieresis Aring Ccedilla Eacute Ntilde Odieresis Udieresis aacute agrave acircumflex adieresis atilde aring ccedilla eacute egrave ecircumflex edieresis iacute igrave icircumflex idieresis ntilde oacute ograve ocircumflex odieresis otilde uacute ugrave ucircumflex udieresis dagger degree cent sterling section bullet paragraph germandbls registered copyright trademark acute dieresis notequal AE Oslash infinity plusminus lessequal greaterequal yen mu partialdiff summation product pi integral ordfeminine ordmasculine Omega ae oslash questiondown exclamdown logicalnot radical florin approxequal Delta guillemotleft guillemotright ellipsis nonbreakingspace Agrave Atilde Otilde OE oe endash emdash quotedblleft quotedblright quoteleft quoteright divide lozenge ydieresis Ydieresis fraction currency guilsinglleft guilsinglright fi fl daggerdbl periodcentered quotesinglbase quotedblbase perthousand Acircumflex Ecircumflex Aacute Edieresis Egrave Iacute Icircumflex Idieresis Igrave Oacute Ocircumflex apple Ograve Uacute Ucircumflex Ugrave dotlessi circumflex tilde macron breve dotaccent ring cedilla hungarumlaut ogonek caron Lslash lslash Scaron scaron Zcaron zcaron brokenbar Eth eth Yacute yacute Thorn thorn minus multiply onesuperior twosuperior threesuperior onehalf onequarter threequarters franc Gbreve gbreve Idotaccent Scedilla scedilla Cacute cacute Ccaron ccaron dcroat"
)

// GlyphNames returns native names by glyph ID, or nil when the font has none.
func (font *Font) GlyphNames() ([]string, error) {
	if font.HasTable("CFF ") {
		cff, err := font.cff()
		if err != nil {
			return nil, err
		}

		if cff.cid {
			return font.postGlyphNames()
		}

		if len(cff.charset) == 0 {
			return nil, fmt.Errorf("%w: predefined CFF expert charset", ErrUnsupported)
		}

		standard := strings.Fields(cffStandardNames)
		names := make([]string, len(cff.charset))

		for index, sid := range cff.charset {
			if int(sid) < len(standard) {
				names[index] = standard[sid]
			} else if int(sid)-391 < len(cff.strings) {
				names[index] = string(cff.strings[int(sid)-391])
			} else {
				return nil, fmt.Errorf("%w: CFF glyph name SID", ErrInvalid)
			}
		}

		return names, nil
	}

	return font.postGlyphNames()
}

func (font *Font) postGlyphNames() ([]string, error) {
	data := font.tables["post"]
	if len(data) < 32 || binary.BigEndian.Uint32(data) == 0x30000 {
		return nil, nil
	}

	standard := strings.Fields(postStandardNames)
	count := int(font.GlyphCount())

	version := binary.BigEndian.Uint32(data)
	if version == 0x10000 {
		if count > len(standard) {
			return nil, ErrInvalid
		}

		return standard[:count], nil
	}

	if version != 0x20000 || len(data) < 34 || int(binary.BigEndian.Uint16(data[32:])) != count || count > (len(data)-34)/2 {
		return nil, fmt.Errorf("%w: post glyph names", ErrUnsupported)
	}

	custom := make([]string, 0)

	for offset := 34 + count*2; offset < len(data); {
		length := int(data[offset])
		offset++

		if length > len(data)-offset {
			return nil, ErrInvalid
		}

		custom = append(custom, string(data[offset:offset+length]))
		offset += length
	}

	names := make([]string, count)

	for index := range names {
		name := int(binary.BigEndian.Uint16(data[34+index*2:]))
		if name < len(standard) {
			names[index] = standard[name]
		} else if name-258 < len(custom) {
			names[index] = custom[name-258]
		} else {
			return nil, ErrInvalid
		}
	}

	return names, nil
}

func (font *Font) installGlyphNames(names []string) error {
	data := make([]byte, 34+len(names)*2)
	copy(data, font.tables["post"])
	binary.BigEndian.PutUint32(data, 0x20000)
	binary.BigEndian.PutUint16(data[32:], uint16(len(names)))

	indices := make(map[string]uint16, len(names))

	for index, name := range strings.Fields(postStandardNames) {
		indices[name] = uint16(index)
	}

	next := 258

	for index, name := range names {
		if len(name) > 255 || len(name) == 0 {
			return fmt.Errorf("%w: post glyph name length", ErrUnrepresentable)
		}

		value, exists := indices[name]
		if !exists {
			if next > 65535 {
				return ErrUnrepresentable
			}

			value = uint16(next)
			indices[name] = value

			next++

			data = append(data, byte(len(name)))
			data = append(data, name...)
		}

		binary.BigEndian.PutUint16(data[34+index*2:], value)
	}

	font.tables["post"] = data

	return nil
}

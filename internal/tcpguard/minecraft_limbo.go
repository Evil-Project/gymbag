package tcpguard

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"math"
	"net"
	"strings"
	"time"

	"gymbag/internal/config"
)

const (
	limboSpawnX = 8.5
	limboSpawnY = 64.0
	limboSpawnZ = 8.5

	limboMinY     = -64
	limboSections = 24 // 384 / 16 (overworld -64..319)

	limboActionBarText = "Open chat (T) and click the verification link"
)

type loginSuccessFormat uint8

const (
	loginSuccessUUIDString loginSuccessFormat = iota
	loginSuccessUUIDNoProps
	loginSuccessModern
)

type chatWireFormat uint8

const (
	chatLegacyNoSender chatWireFormat = iota
	chatLegacyWithSender
	chatSystem119VarInt
	chatSystemJSONBool
	chatSystemNBTBool
)

// mcLimboProto holds exact per-protocol-version packet IDs and wire layout flags
// for Minecraft Java Edition 1.13–26.3 (protocol versions 393–777).
type mcLimboProto struct {
	loginSuccessFmt          loginSuccessFormat
	loginSuccessHasStrictErr bool
	loginSuccessHasSessionID bool

	hasConfigState     bool
	cfgUsesKnownPacks  bool
	knownPackVersions  []string
	cfgDisconnect      int32
	cfgFinishC         int32
	cfgKeepAliveC      int32
	cfgRegistry        int32
	cfgEnabledFeatures int32
	cfgUpdateTags      int32
	cfgKnownPacksC     int32
	cfgFinishS         int32
	cfgKeepAliveS      int32
	cfgKnownPacksS     int32

	loginHasSeaLevel     bool
	loginHasOnlineMode   bool
	loginPrevGameModeOpt bool

	sendChunks              bool
	sendGameEvent13         bool
	hasChunkBatch           bool
	chunkHeightmapsNamedNBT bool
	chunkHeightmapsPrefixed bool
	palettedNoDataLen       bool
	sectionHasFluidCount    bool
	lightHasTrustEdges      bool
	lightMasksByteArray     bool

	posHasDismount    bool
	posNewFormat      bool
	chatFmt           chatWireFormat
	disconnectUsesNBT bool
	modernTextEvents  bool
	hasTransfer       bool

	// Clientbound Play packet IDs
	playChunkBatchFinished int32
	playChunkBatchStart    int32
	playDisconnect         int32
	playGameEvent          int32
	playKeepAliveC         int32
	playChunk              int32
	playLogin              int32
	playAbilities          int32
	playPosC               int32
	playCenterChunk        int32
	playSystemChat         int32
	playTransfer           int32

	// Serverbound Play packet IDs
	playKeepAliveS int32
	playChatS      int32
	playPosS       int32
	playPosRotS    int32
}

const (
	mcLoginSuccessPacketID = 0x02
	mcLoginAckPacketID     = 0x03

	// Legacy test/default aliases matching 1.20.5–26.2 Configuration IDs.
	mcCfgDisconnectPacketID      = 0x02
	mcCfgFinishCPacketID         = 0x03
	mcCfgKeepAliveCPacketID      = 0x04
	mcCfgRegistryPacketID        = 0x07
	mcCfgEnabledFeaturesPacketID = 0x0C
	mcCfgUpdateTagsPacketID      = 0x0D
	mcCfgKnownPacksCPacketID     = 0x0E

	mcCfgFinishSPacketID     = 0x03
	mcCfgKeepAliveSPacketID  = 0x04
	mcCfgKnownPacksSPacketID = 0x07
)

func protoPre118Base(disc, gameEvent, kaC, chunk, login, abil, posC, center, chatC, kaS, chatS, posS, posRotS int32, ls loginSuccessFormat, chat chatWireFormat, dismount bool) mcLimboProto {
	return mcLimboProto{
		loginSuccessFmt: ls,
		chatFmt:         chat,
		posHasDismount:  dismount,
		playDisconnect:  disc,
		playGameEvent:   gameEvent,
		playKeepAliveC:  kaC,
		playChunk:       chunk,
		playLogin:       login,
		playAbilities:   abil,
		playPosC:        posC,
		playCenterChunk: center,
		playSystemChat:  chatC,
		playKeepAliveS:  kaS,
		playChatS:       chatS,
		playPosS:        posS,
		playPosRotS:     posRotS,
	}
}

func proto118To1201Base(disc, gameEvent, kaC, chunk, login, abil, posC, center, chatC, kaS, chatS, posS, posRotS int32, ls loginSuccessFormat, chat chatWireFormat, dismount, trustEdges bool) mcLimboProto {
	return mcLimboProto{
		loginSuccessFmt:         ls,
		sendChunks:              true,
		chunkHeightmapsNamedNBT: true,
		lightHasTrustEdges:      trustEdges,
		posHasDismount:          dismount,
		chatFmt:                 chat,
		playDisconnect:          disc,
		playGameEvent:           gameEvent,
		playKeepAliveC:          kaC,
		playChunk:               chunk,
		playLogin:               login,
		playAbilities:           abil,
		playPosC:                posC,
		playCenterChunk:         center,
		playSystemChat:          chatC,
		playKeepAliveS:          kaS,
		playChatS:               chatS,
		playPosS:                posS,
		playPosRotS:             posRotS,
	}
}

func proto1205PlusBase(knownPacks []string) mcLimboProto {
	return mcLimboProto{
		loginSuccessFmt:    loginSuccessModern,
		hasConfigState:     true,
		cfgUsesKnownPacks:  true,
		knownPackVersions:  knownPacks,
		cfgDisconnect:      0x02,
		cfgFinishC:         0x03,
		cfgKeepAliveC:      0x04,
		cfgRegistry:        0x07,
		cfgEnabledFeatures: 0x0C,
		cfgUpdateTags:      0x0D,
		cfgKnownPacksC:     0x0E,
		cfgFinishS:         0x03,
		cfgKeepAliveS:      0x04,
		cfgKnownPacksS:     0x07,
		sendChunks:         true,
		sendGameEvent13:    true,
		hasChunkBatch:      true,
		chatFmt:            chatSystemNBTBool,
		disconnectUsesNBT:  true,
		hasTransfer:        true,
	}
}

var limboProtoTable = func() map[int32]mcLimboProto {
	m := make(map[int32]mcLimboProto, 44)

	// 1.13 – 1.13.2
	for _, pv := range []int32{393, 401, 404} {
		m[pv] = protoPre118Base(0x1B, 0x20, 0x21, 0x22, 0x25, 0x2E, 0x32, -1, 0x0E, 0x0E, 0x02, 0x10, 0x11, loginSuccessUUIDString, chatLegacyNoSender, false)
	}
	// 1.14 – 1.14.4
	for _, pv := range []int32{477, 480, 485, 490, 498} {
		m[pv] = protoPre118Base(0x1A, 0x1E, 0x20, 0x21, 0x25, 0x31, 0x35, 0x40, 0x0E, 0x0F, 0x03, 0x11, 0x12, loginSuccessUUIDString, chatLegacyNoSender, false)
	}
	// 1.15 – 1.15.2
	for _, pv := range []int32{573, 575, 578} {
		m[pv] = protoPre118Base(0x1B, 0x1F, 0x21, 0x22, 0x26, 0x32, 0x36, 0x41, 0x0F, 0x0F, 0x03, 0x11, 0x12, loginSuccessUUIDString, chatLegacyNoSender, false)
	}
	// 1.16 – 1.16.1
	for _, pv := range []int32{735, 736} {
		m[pv] = protoPre118Base(0x1A, 0x1E, 0x20, 0x21, 0x25, 0x31, 0x35, 0x40, 0x0E, 0x10, 0x03, 0x12, 0x13, loginSuccessUUIDNoProps, chatLegacyWithSender, false)
	}
	// 1.16.2 – 1.16.5
	for _, pv := range []int32{751, 753, 754} {
		m[pv] = protoPre118Base(0x19, 0x1D, 0x1F, 0x20, 0x24, 0x30, 0x34, 0x40, 0x0E, 0x10, 0x03, 0x12, 0x13, loginSuccessUUIDNoProps, chatLegacyWithSender, false)
	}
	// 1.17 – 1.17.1
	for _, pv := range []int32{755, 756} {
		m[pv] = protoPre118Base(0x1A, 0x1E, 0x21, 0x22, 0x26, 0x32, 0x38, 0x49, 0x0F, 0x0F, 0x03, 0x11, 0x12, loginSuccessUUIDNoProps, chatLegacyWithSender, true)
	}
	// 1.18 – 1.18.2
	for _, pv := range []int32{757, 758} {
		m[pv] = proto118To1201Base(0x1A, 0x1E, 0x21, 0x22, 0x26, 0x32, 0x38, 0x49, 0x0F, 0x0F, 0x03, 0x11, 0x12, loginSuccessUUIDNoProps, chatLegacyWithSender, true, true)
	}
	// 1.19
	m[759] = proto118To1201Base(0x17, 0x1B, 0x1E, 0x1F, 0x23, 0x2F, 0x36, 0x48, 0x5F, 0x11, 0x04, 0x13, 0x14, loginSuccessModern, chatSystem119VarInt, true, true)
	// 1.19.1 / 1.19.2
	m[760] = proto118To1201Base(0x19, 0x1D, 0x20, 0x21, 0x25, 0x31, 0x39, 0x4B, 0x62, 0x12, 0x05, 0x14, 0x15, loginSuccessModern, chatSystemJSONBool, true, true)
	// 1.19.3
	m[761] = proto118To1201Base(0x17, 0x1C, 0x1F, 0x20, 0x24, 0x30, 0x38, 0x4A, 0x60, 0x11, 0x05, 0x13, 0x14, loginSuccessModern, chatSystemJSONBool, true, true)
	// 1.19.4
	m[762] = proto118To1201Base(0x1A, 0x1F, 0x23, 0x24, 0x28, 0x34, 0x3C, 0x4E, 0x64, 0x12, 0x05, 0x14, 0x15, loginSuccessModern, chatSystemJSONBool, false, true)
	// 1.20 / 1.20.1
	m[763] = proto118To1201Base(0x1A, 0x1F, 0x23, 0x24, 0x28, 0x34, 0x3C, 0x4E, 0x64, 0x12, 0x05, 0x14, 0x15, loginSuccessModern, chatSystemJSONBool, false, false)

	// 1.20.2
	m[764] = mcLimboProto{
		loginSuccessFmt:        loginSuccessModern,
		hasConfigState:         true,
		cfgDisconnect:          0x01,
		cfgFinishC:             0x02,
		cfgKeepAliveC:          0x03,
		cfgRegistry:            0x05,
		cfgFinishS:             0x02,
		cfgKeepAliveS:          0x03,
		sendChunks:             true,
		hasChunkBatch:          true,
		chatFmt:                chatSystemJSONBool,
		playChunkBatchFinished: 0x0C,
		playChunkBatchStart:    0x0D,
		playDisconnect:         0x1B,
		playGameEvent:          0x20,
		playKeepAliveC:         0x24,
		playChunk:              0x25,
		playLogin:              0x29,
		playAbilities:          0x36,
		playPosC:               0x3E,
		playCenterChunk:        0x50,
		playSystemChat:         0x67,
		playKeepAliveS:         0x14,
		playChatS:              0x05,
		playPosS:               0x16,
		playPosRotS:            0x17,
	}

	// 1.20.3 / 1.20.4
	m[765] = mcLimboProto{
		loginSuccessFmt:        loginSuccessModern,
		hasConfigState:         true,
		cfgDisconnect:          0x01,
		cfgFinishC:             0x02,
		cfgKeepAliveC:          0x03,
		cfgRegistry:            0x05,
		cfgFinishS:             0x02,
		cfgKeepAliveS:          0x03,
		sendChunks:             true,
		sendGameEvent13:        true,
		hasChunkBatch:          true,
		chatFmt:                chatSystemNBTBool,
		disconnectUsesNBT:      true,
		playChunkBatchFinished: 0x0C,
		playChunkBatchStart:    0x0D,
		playDisconnect:         0x1B,
		playGameEvent:          0x20,
		playKeepAliveC:         0x24,
		playChunk:              0x25,
		playLogin:              0x29,
		playAbilities:          0x36,
		playPosC:               0x3E,
		playCenterChunk:        0x52,
		playSystemChat:         0x69,
		playKeepAliveS:         0x15,
		playChatS:              0x05,
		playPosS:               0x17,
		playPosRotS:            0x18,
	}

	// 1.20.5 / 1.20.6
	p766 := proto1205PlusBase([]string{"1.20.5", "1.20.6"})
	p766.loginSuccessHasStrictErr = true
	p766.playChunkBatchFinished = 0x0C
	p766.playChunkBatchStart = 0x0D
	p766.playDisconnect = 0x1D
	p766.playGameEvent = 0x22
	p766.playKeepAliveC = 0x26
	p766.playChunk = 0x27
	p766.playLogin = 0x2B
	p766.playAbilities = 0x38
	p766.playPosC = 0x40
	p766.playCenterChunk = 0x54
	p766.playSystemChat = 0x6C
	p766.playTransfer = 0x73
	p766.playKeepAliveS = 0x18
	p766.playChatS = 0x06
	p766.playPosS = 0x1A
	p766.playPosRotS = 0x1B
	m[766] = p766

	// 1.21 / 1.21.1
	p767 := p766
	p767.knownPackVersions = []string{"1.21", "1.21.1"}
	m[767] = p767

	// 1.21.2 / 1.21.3
	p768 := proto1205PlusBase([]string{"1.21.2", "1.21.3"})
	p768.loginHasSeaLevel = true
	p768.posNewFormat = true
	p768.playChunkBatchFinished = 0x0C
	p768.playChunkBatchStart = 0x0D
	p768.playDisconnect = 0x1D
	p768.playGameEvent = 0x23
	p768.playKeepAliveC = 0x27
	p768.playChunk = 0x28
	p768.playLogin = 0x2C
	p768.playAbilities = 0x3A
	p768.playPosC = 0x42
	p768.playCenterChunk = 0x58
	p768.playSystemChat = 0x73
	p768.playTransfer = 0x7A
	p768.playKeepAliveS = 0x1A
	p768.playChatS = 0x07
	p768.playPosS = 0x1C
	p768.playPosRotS = 0x1D
	m[768] = p768

	// 1.21.4
	p769 := p768
	p769.knownPackVersions = []string{"1.21.4"}
	m[769] = p769

	// 1.21.5
	p770 := proto1205PlusBase([]string{"1.21.5"})
	p770.loginHasSeaLevel = true
	p770.posNewFormat = true
	p770.chunkHeightmapsPrefixed = true
	p770.palettedNoDataLen = true
	p770.modernTextEvents = true
	p770.playChunkBatchFinished = 0x0B
	p770.playChunkBatchStart = 0x0C
	p770.playDisconnect = 0x1C
	p770.playGameEvent = 0x22
	p770.playKeepAliveC = 0x26
	p770.playChunk = 0x27
	p770.playLogin = 0x2B
	p770.playAbilities = 0x39
	p770.playPosC = 0x41
	p770.playCenterChunk = 0x57
	p770.playSystemChat = 0x72
	p770.playTransfer = 0x7A
	p770.playKeepAliveS = 0x1A
	p770.playChatS = 0x07
	p770.playPosS = 0x1C
	p770.playPosRotS = 0x1D
	m[770] = p770

	// 1.21.6
	p771 := p770
	p771.knownPackVersions = []string{"1.21.6"}
	p771.playKeepAliveS = 0x1B
	p771.playChatS = 0x08
	p771.playPosS = 0x1D
	p771.playPosRotS = 0x1E
	m[771] = p771

	// 1.21.7 / 1.21.8
	p772 := p771
	p772.knownPackVersions = []string{"1.21.7", "1.21.8"}
	m[772] = p772

	// 1.21.9 / 1.21.10
	p773 := p771
	p773.knownPackVersions = []string{"1.21.9", "1.21.10"}
	p773.playDisconnect = 0x20
	p773.playGameEvent = 0x26
	p773.playKeepAliveC = 0x2B
	p773.playChunk = 0x2C
	p773.playLogin = 0x30
	p773.playAbilities = 0x3E
	p773.playPosC = 0x46
	p773.playCenterChunk = 0x5C
	p773.playSystemChat = 0x77
	p773.playTransfer = 0x7F
	m[773] = p773

	// 1.21.11
	p774 := p773
	p774.knownPackVersions = []string{"1.21.11"}
	m[774] = p774

	// 26.1 / 26.1.1 / 26.1.2
	p775 := p773
	p775.knownPackVersions = []string{"26.1", "26.1.1", "26.1.2"}
	p775.sectionHasFluidCount = true
	p775.playKeepAliveC = 0x2C
	p775.playChunk = 0x2D
	p775.playLogin = 0x31
	p775.playAbilities = 0x40
	p775.playPosC = 0x48
	p775.playCenterChunk = 0x5E
	p775.playSystemChat = 0x79
	p775.playTransfer = 0x81
	p775.playKeepAliveS = 0x1C
	p775.playChatS = 0x09
	p775.playPosS = 0x1E
	p775.playPosRotS = 0x1F
	m[775] = p775

	// 26.2
	p776 := p775
	p776.knownPackVersions = []string{"26.2"}
	p776.loginSuccessHasSessionID = true
	p776.loginHasOnlineMode = true
	m[776] = p776

	// 26.3
	p777 := p776
	p777.knownPackVersions = []string{"26.3"}
	p777.cfgEnabledFeatures = 0x0D
	p777.cfgUpdateTags = 0x0E
	p777.cfgKnownPacksC = 0x0F
	p777.loginPrevGameModeOpt = true
	p777.lightMasksByteArray = true
	p777.playGameEvent = 0x27
	p777.playKeepAliveC = 0x2D
	p777.playChunk = 0x2E
	p777.playLogin = 0x32
	p777.playAbilities = 0x41
	p777.playPosC = 0x49
	p777.playCenterChunk = 0x60
	p777.playSystemChat = 0x7C
	p777.playTransfer = 0x84
	m[777] = p777

	return m
}()

func lookupLimboProto(protoVer int32) (mcLimboProto, bool) {
	spec, ok := limboProtoTable[protoVer]
	return spec, ok
}

func supportsLimbo(protoVer int32) bool {
	_, ok := lookupLimboProto(protoVer)
	return ok
}

// --- Binary & Network NBT helpers ---

func buildMCPacket(packetID int32, payload []byte) []byte {
	var hdr [10]byte
	pidBytes := AppendVarInt(hdr[:0], packetID)
	bodyLen := len(pidBytes) + len(payload)

	var lenBuf [10]byte
	lenBytes := AppendVarInt(lenBuf[:0], int32(bodyLen))

	frame := make([]byte, 0, len(lenBytes)+bodyLen)
	frame = append(frame, lenBytes...)
	frame = append(frame, pidBytes...)
	frame = append(frame, payload...)
	return frame
}

func appendMCString(dst []byte, s string) []byte {
	dst = AppendVarInt(dst, int32(len(s)))
	return append(dst, s...)
}

func appendU16(dst []byte, v uint16) []byte {
	return binary.BigEndian.AppendUint16(dst, v)
}

func appendU32(dst []byte, v uint32) []byte {
	return binary.BigEndian.AppendUint32(dst, v)
}

func appendU64(dst []byte, v uint64) []byte {
	return binary.BigEndian.AppendUint64(dst, v)
}

func appendF32(dst []byte, v float32) []byte {
	return appendU32(dst, math.Float32bits(v))
}

func appendF64(dst []byte, v float64) []byte {
	return appendU64(dst, math.Float64bits(v))
}

const (
	nbtTagEnd       byte = 0x00
	nbtTagByte      byte = 0x01
	nbtTagString    byte = 0x08
	nbtTagList      byte = 0x09
	nbtTagCompound  byte = 0x0A
	nbtTagLongArray byte = 0x0C
)

func nbtWriteName(dst []byte, name string) []byte {
	dst = appendU16(dst, uint16(len(name)))
	return append(dst, name...)
}

func nbtWriteStringPayload(dst []byte, s string) []byte {
	dst = appendU16(dst, uint16(len(s)))
	return append(dst, s...)
}

func nbtFieldByte(dst []byte, name string, v byte) []byte {
	dst = append(dst, nbtTagByte)
	dst = nbtWriteName(dst, name)
	return append(dst, v)
}

func nbtFieldString(dst []byte, name, v string) []byte {
	dst = append(dst, nbtTagString)
	dst = nbtWriteName(dst, name)
	return nbtWriteStringPayload(dst, v)
}

func nbtStartCompoundField(dst []byte, name string) []byte {
	dst = append(dst, nbtTagCompound)
	return nbtWriteName(dst, name)
}

func nbtStartRootCompound(dst []byte) []byte {
	// Network NBT (1.20.2+) omits the root compound's name.
	return append(dst, nbtTagCompound)
}

func nbtEndCompound(dst []byte) []byte {
	return append(dst, nbtTagEnd)
}

func encodeNBTSimpleText(text, color string, bold bool) []byte {
	var b []byte
	b = nbtStartRootCompound(b)
	b = nbtFieldString(b, "text", text)
	if color != "" {
		b = nbtFieldString(b, "color", color)
	}
	if bold {
		b = nbtFieldByte(b, "bold", 1)
	}
	b = nbtEndCompound(b)
	return b
}

func encodeNBTVerifyChat(verifyURL, username string, modernEvents, hasTransfer bool) []byte {
	greeting := "Verification required before joining.\n"
	if strings.TrimSpace(username) != "" {
		greeting = "Verification required for " + username + " before joining.\n"
	}
	footer := "\nOnce verified, you will be prompted to reconnect and enter the server."
	if hasTransfer {
		footer = "\nYou will be redirected to the server automatically once verified."
	}

	var b []byte
	b = nbtStartRootCompound(b)
	b = nbtFieldString(b, "text", "")

	// extra: TAG_List of TAG_Compound (5 items)
	b = append(b, nbtTagList)
	b = nbtWriteName(b, "extra")
	b = append(b, nbtTagCompound)
	b = appendU32(b, 5)

	// 1. Header
	b = nbtFieldString(b, "text", "[Gymbag] ")
	b = nbtFieldString(b, "color", "gold")
	b = nbtFieldByte(b, "bold", 1)
	b = nbtEndCompound(b)

	// 2. Greeting
	b = nbtFieldString(b, "text", greeting)
	b = nbtFieldString(b, "color", "white")
	b = nbtEndCompound(b)

	// 3. Prompt
	b = nbtFieldString(b, "text", "Click to verify in your browser:\n")
	b = nbtFieldString(b, "color", "gray")
	b = nbtEndCompound(b)

	// 4. Clickable link
	b = nbtFieldString(b, "text", verifyURL)
	b = nbtFieldString(b, "color", "aqua")
	b = nbtFieldByte(b, "underlined", 1)
	if modernEvents {
		b = nbtStartCompoundField(b, "click_event")
		b = nbtFieldString(b, "action", "open_url")
		b = nbtFieldString(b, "url", verifyURL)
		b = nbtEndCompound(b)

		b = nbtStartCompoundField(b, "hover_event")
		b = nbtFieldString(b, "action", "show_text")
		b = nbtStartCompoundField(b, "value")
		b = nbtFieldString(b, "text", "Click to open verification page")
		b = nbtEndCompound(b)
		b = nbtEndCompound(b)
	} else {
		b = nbtStartCompoundField(b, "clickEvent")
		b = nbtFieldString(b, "action", "open_url")
		b = nbtFieldString(b, "value", verifyURL)
		b = nbtEndCompound(b)

		b = nbtStartCompoundField(b, "hoverEvent")
		b = nbtFieldString(b, "action", "show_text")
		b = nbtStartCompoundField(b, "contents")
		b = nbtFieldString(b, "text", "Click to open verification page")
		b = nbtEndCompound(b)
		b = nbtEndCompound(b)
	}
	b = nbtEndCompound(b)

	// 5. Footer
	b = nbtFieldString(b, "text", footer)
	b = nbtFieldString(b, "color", "gray")
	b = nbtEndCompound(b)

	b = nbtEndCompound(b)
	return b
}

func encodeNBTVerifyCompleteChat(hasTransfer bool) []byte {
	msg := "Verification complete! Reconnect to enter the server."
	if hasTransfer {
		msg = "Verification complete! Redirecting you to the server..."
	}

	var b []byte
	b = nbtStartRootCompound(b)
	b = nbtFieldString(b, "text", "")

	b = append(b, nbtTagList)
	b = nbtWriteName(b, "extra")
	b = append(b, nbtTagCompound)
	b = appendU32(b, 2)

	b = nbtFieldString(b, "text", "[Gymbag] ")
	b = nbtFieldString(b, "color", "gold")
	b = nbtFieldByte(b, "bold", 1)
	b = nbtEndCompound(b)

	b = nbtFieldString(b, "text", msg)
	b = nbtFieldString(b, "color", "green")
	b = nbtEndCompound(b)

	b = nbtEndCompound(b)
	return b
}

func encodeNBTEmptyHeightmaps() []byte {
	var b []byte
	b = nbtStartRootCompound(b)
	b = append(b, nbtTagLongArray)
	b = nbtWriteName(b, "MOTION_BLOCKING")
	b = appendU32(b, 37)
	for i := 0; i < 37; i++ {
		b = appendU64(b, 0)
	}
	b = nbtEndCompound(b)
	return b
}

// --- Packet builders ---

func offlineUUID(username string) [16]byte {
	sum := md5.Sum([]byte("OfflinePlayer:" + username))
	sum[6] = (sum[6] & 0x0F) | 0x30 // Version 3
	sum[8] = (sum[8] & 0x3F) | 0x80 // RFC 4122 variant
	return sum
}

func randomUUIDv4() [16]byte {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = (id[6] & 0x0F) | 0x40 // Version 4
	id[8] = (id[8] & 0x3F) | 0x80 // RFC 4122 variant
	return id
}

func buildMCLoginSuccessPacket(spec mcLimboProto, uuid [16]byte, username string) []byte {
	var p []byte
	switch spec.loginSuccessFmt {
	case loginSuccessUUIDString:
		p = appendMCString(p, formatUUIDHyphenated(uuid))
		p = appendMCString(p, username)
	case loginSuccessUUIDNoProps:
		p = append(p, uuid[:]...)
		p = appendMCString(p, username)
	default: // loginSuccessModern
		p = append(p, uuid[:]...)
		p = appendMCString(p, username)
		p = AppendVarInt(p, 0) // properties count
		if spec.loginSuccessHasStrictErr {
			p = append(p, 0) // strictErrorHandling = false
		}
		if spec.loginSuccessHasSessionID {
			sessionID := randomUUIDv4()
			p = append(p, sessionID[:]...)
		}
	}
	return buildMCPacket(mcLoginSuccessPacketID, p)
}

func buildMCUpdateEnabledFeaturesPacket(spec mcLimboProto) []byte {
	var p []byte
	p = AppendVarInt(p, 1)
	p = appendMCString(p, "minecraft:vanilla")
	return buildMCPacket(spec.cfgEnabledFeatures, p)
}

func buildMCKnownPacksPacket(spec mcLimboProto) []byte {
	var p []byte
	p = AppendVarInt(p, int32(len(spec.knownPackVersions)))
	for _, v := range spec.knownPackVersions {
		p = appendMCString(p, "minecraft")
		p = appendMCString(p, "core")
		p = appendMCString(p, v)
	}
	return buildMCPacket(spec.cfgKnownPacksC, p)
}

func parseServerKnownPacksHasCore(payload []byte) bool {
	count, rest, err := readVarIntBytes(payload)
	if err != nil || count <= 0 || count > 64 {
		return false
	}
	for i := int32(0); i < count; i++ {
		var ns, id string
		ns, rest, err = ReadMCString(rest)
		if err != nil {
			return false
		}
		id, rest, err = ReadMCString(rest)
		if err != nil {
			return false
		}
		_, rest, err = ReadMCString(rest)
		if err != nil {
			return false
		}
		if ns == "minecraft" && id == "core" {
			return true
		}
	}
	return false
}

var baseDamageTypes766 = []string{
	"minecraft:arrow",
	"minecraft:bad_respawn_point",
	"minecraft:cactus",
	"minecraft:cramming",
	"minecraft:dragon_breath",
	"minecraft:drown",
	"minecraft:dry_out",
	"minecraft:explosion",
	"minecraft:fall",
	"minecraft:falling_anvil",
	"minecraft:falling_block",
	"minecraft:falling_stalactite",
	"minecraft:fireball",
	"minecraft:fireworks",
	"minecraft:fly_into_wall",
	"minecraft:freeze",
	"minecraft:generic",
	"minecraft:generic_kill",
	"minecraft:hot_floor",
	"minecraft:in_fire",
	"minecraft:in_wall",
	"minecraft:indirect_magic",
	"minecraft:lava",
	"minecraft:lightning_bolt",
	"minecraft:magic",
	"minecraft:mob_attack",
	"minecraft:mob_attack_no_aggro",
	"minecraft:mob_projectile",
	"minecraft:on_fire",
	"minecraft:out_of_world",
	"minecraft:outside_border",
	"minecraft:player_attack",
	"minecraft:player_explosion",
	"minecraft:sonic_boom",
	"minecraft:spit",
	"minecraft:stalagmite",
	"minecraft:starve",
	"minecraft:sting",
	"minecraft:sweet_berry_bush",
	"minecraft:thorns",
	"minecraft:thrown",
	"minecraft:trident",
	"minecraft:unattributed_fireball",
	"minecraft:wind_charge",
	"minecraft:wither",
	"minecraft:wither_skull",
}

func buildRegistryDataPacket(packetID int32, registryID string, entries []string) []byte {
	var p []byte
	p = appendMCString(p, registryID)
	p = AppendVarInt(p, int32(len(entries)))
	for _, entry := range entries {
		p = appendMCString(p, entry)
		p = append(p, 0x00) // hasData = false (client resolves from known pack minecraft:core)
	}
	return buildMCPacket(packetID, p)
}

func buildMCRegistryDataPackets(protoVer int32, spec mcLimboProto) [][]byte {
	damageTypes := make([]string, 0, len(baseDamageTypes766)+5)
	damageTypes = append(damageTypes, baseDamageTypes766...)
	if protoVer >= 767 {
		damageTypes = append(damageTypes, "minecraft:campfire")
	}
	if protoVer >= 768 {
		damageTypes = append(damageTypes, "minecraft:ender_pearl", "minecraft:mace_smash")
	}
	if protoVer >= 774 {
		damageTypes = append(damageTypes, "minecraft:spear")
	}
	if protoVer >= 776 {
		damageTypes = append(damageTypes, "minecraft:sulfur_cube_hot")
	}

	regPID := spec.cfgRegistry
	var pkts [][]byte
	if protoVer >= 775 {
		pkts = append(pkts, buildRegistryDataPacket(regPID, "minecraft:world_clock", []string{
			"minecraft:overworld",
			"minecraft:the_end",
		}))
	}
	pkts = append(pkts,
		buildRegistryDataPacket(regPID, "minecraft:dimension_type", []string{"minecraft:overworld"}),
		// Keep minecraft:plains at index 0 to match single-valued biome palette ID 0 in buildMCLimboChunkPacket.
		buildRegistryDataPacket(regPID, "minecraft:worldgen/biome", []string{"minecraft:plains", "minecraft:taiga"}),
		buildRegistryDataPacket(regPID, "minecraft:chat_type", []string{
			"minecraft:chat",
			"minecraft:emote_command",
			"minecraft:msg_command_incoming",
			"minecraft:msg_command_outgoing",
			"minecraft:say_command",
			"minecraft:team_msg_command_incoming",
			"minecraft:team_msg_command_outgoing",
		}),
		buildRegistryDataPacket(regPID, "minecraft:damage_type", damageTypes),
		buildRegistryDataPacket(regPID, "minecraft:wolf_variant", []string{"minecraft:pale"}),
	)
	if protoVer >= 767 {
		pkts = append(pkts, buildRegistryDataPacket(regPID, "minecraft:painting_variant", []string{"minecraft:kebab"}))
	}
	if protoVer >= 770 {
		pkts = append(pkts,
			buildRegistryDataPacket(regPID, "minecraft:cat_variant", []string{"minecraft:tabby"}),
			buildRegistryDataPacket(regPID, "minecraft:chicken_variant", []string{
				"minecraft:cold",
				"minecraft:temperate",
				"minecraft:warm",
			}),
			buildRegistryDataPacket(regPID, "minecraft:cow_variant", []string{"minecraft:temperate"}),
			buildRegistryDataPacket(regPID, "minecraft:frog_variant", []string{"minecraft:temperate"}),
			buildRegistryDataPacket(regPID, "minecraft:pig_variant", []string{"minecraft:temperate"}),
			buildRegistryDataPacket(regPID, "minecraft:wolf_sound_variant", []string{"minecraft:classic"}),
		)
	}
	if protoVer >= 771 {
		pkts = append(pkts, buildRegistryDataPacket(regPID, "minecraft:dialog", []string{
			"minecraft:server_links",
			"minecraft:custom_options",
			"minecraft:quick_actions",
		}))
	}
	if protoVer >= 774 {
		pkts = append(pkts,
			// Keep alphabetical order so IDs match buildMCUpdateTagsPacket (0=day, 1=early_game, 2=moon, 3=villager_schedule).
			buildRegistryDataPacket(regPID, "minecraft:timeline", []string{
				"minecraft:day",
				"minecraft:early_game",
				"minecraft:moon",
				"minecraft:villager_schedule",
			}),
			buildRegistryDataPacket(regPID, "minecraft:zombie_nautilus_variant", []string{"minecraft:temperate"}),
		)
	}
	if protoVer >= 775 {
		jukeboxSongs := []string{
			"minecraft:11",
			"minecraft:13",
			"minecraft:5",
			"minecraft:blocks",
			"minecraft:cat",
			"minecraft:chirp",
			"minecraft:creator",
			"minecraft:creator_music_box",
			"minecraft:far",
			"minecraft:lava_chicken",
			"minecraft:mall",
			"minecraft:mellohi",
			"minecraft:otherside",
			"minecraft:pigstep",
			"minecraft:precipice",
			"minecraft:relic",
			"minecraft:stal",
			"minecraft:strad",
			"minecraft:tears",
			"minecraft:wait",
			"minecraft:ward",
		}
		if protoVer >= 776 {
			jukeboxSongs = append(jukeboxSongs, "minecraft:bounce")
		}
		pkts = append(pkts,
			buildRegistryDataPacket(regPID, "minecraft:banner_pattern", []string{"minecraft:base"}),
			buildRegistryDataPacket(regPID, "minecraft:cat_sound_variant", []string{"minecraft:classic"}),
			buildRegistryDataPacket(regPID, "minecraft:chicken_sound_variant", []string{"minecraft:classic"}),
			buildRegistryDataPacket(regPID, "minecraft:cow_sound_variant", []string{"minecraft:classic"}),
			buildRegistryDataPacket(regPID, "minecraft:enchantment", []string{"minecraft:aqua_affinity"}),
			// Keep alphabetical order so IDs match buildMCUpdateTagsPacket.
			buildRegistryDataPacket(regPID, "minecraft:instrument", []string{
				"minecraft:admire_goat_horn",
				"minecraft:call_goat_horn",
				"minecraft:dream_goat_horn",
				"minecraft:feel_goat_horn",
				"minecraft:ponder_goat_horn",
				"minecraft:seek_goat_horn",
				"minecraft:sing_goat_horn",
				"minecraft:yearn_goat_horn",
			}),
			buildRegistryDataPacket(regPID, "minecraft:jukebox_song", jukeboxSongs),
			buildRegistryDataPacket(regPID, "minecraft:pig_sound_variant", []string{"minecraft:classic"}),
			buildRegistryDataPacket(regPID, "minecraft:test_environment", []string{"minecraft:default"}),
			buildRegistryDataPacket(regPID, "minecraft:test_instance", []string{"minecraft:always_pass"}),
			buildRegistryDataPacket(regPID, "minecraft:trim_material", []string{
				"minecraft:amethyst",
				"minecraft:copper",
				"minecraft:diamond",
				"minecraft:emerald",
				"minecraft:gold",
				"minecraft:iron",
				"minecraft:lapis",
				"minecraft:netherite",
				"minecraft:quartz",
				"minecraft:redstone",
				"minecraft:resin",
			}),
			buildRegistryDataPacket(regPID, "minecraft:trim_pattern", []string{"minecraft:sentry"}),
		)
	}
	if protoVer >= 776 {
		pkts = append(pkts, buildRegistryDataPacket(regPID, "minecraft:sulfur_cube_archetype", []string{
			"minecraft:bouncy",
			"minecraft:explosive",
			"minecraft:fast_flat",
			"minecraft:fast_sliding",
			"minecraft:high_resistance",
			"minecraft:hot",
			"minecraft:light",
			"minecraft:regular",
			"minecraft:slow_bouncy",
			"minecraft:slow_flat",
			"minecraft:slow_sliding",
			"minecraft:sticky",
		}))
	}
	if protoVer >= 777 {
		pkts = append(pkts,
			buildRegistryDataPacket(regPID, "minecraft:decorated_pot_pattern", []string{
				"minecraft:angler",
				"minecraft:archer",
				"minecraft:arms_up",
				"minecraft:blade",
				"minecraft:brewer",
				"minecraft:burn",
				"minecraft:danger",
				"minecraft:explorer",
				"minecraft:flow",
				"minecraft:friend",
				"minecraft:guster",
				"minecraft:heart",
				"minecraft:heartbreak",
				"minecraft:howl",
				"minecraft:miner",
				"minecraft:mourner",
				"minecraft:plenty",
				"minecraft:prize",
				"minecraft:scrape",
				"minecraft:sheaf",
				"minecraft:shelter",
				"minecraft:skull",
				"minecraft:snort",
			}),
			buildRegistryDataPacket(regPID, "minecraft:block_transformer", []string{"minecraft:axe", "minecraft:hoe", "minecraft:shovel"}),
			buildRegistryDataPacket(regPID, "minecraft:worldgen/block_state_provider", []string{
				"minecraft:cave_vines_body",
				"minecraft:cave_vines_head",
				"minecraft:flower_flower_forest",
				"minecraft:flower_meadow",
				"minecraft:flower_plain",
				"minecraft:mangrove_propagule",
				"minecraft:podzol_beneath_tree",
				"minecraft:soil_beneath_tree",
			}),
		)
	}
	return pkts
}

func buildMCPlayLoginPacket(protoVer int32, spec mcLimboProto) []byte {
	var p []byte
	p = appendU32(p, 1) // entityId = 1

	switch {
	case protoVer <= 404: // 1.13 – 1.13.2
		p = append(p, 2)    // gamemode = 2 (Adventure)
		p = appendU32(p, 0) // dimension = 0 (overworld)
		p = append(p, 0)    // difficulty = 0 (peaceful)
		p = append(p, 1)    // maxPlayers = 1
		p = appendMCString(p, "flat")
		p = append(p, 0) // reducedDebugInfo = false

	case protoVer <= 498: // 1.14 – 1.14.4
		p = append(p, 2)    // gamemode = 2
		p = appendU32(p, 0) // dimension = 0
		p = append(p, 1)    // maxPlayers = 1
		p = appendMCString(p, "flat")
		p = AppendVarInt(p, 2) // viewDistance
		p = append(p, 0)       // reducedDebugInfo = false

	case protoVer <= 578: // 1.15 – 1.15.2
		p = append(p, 2)    // gamemode = 2
		p = appendU32(p, 0) // dimension = 0
		p = appendU64(p, 0) // hashedSeed
		p = append(p, 1)    // maxPlayers = 1
		p = appendMCString(p, "flat")
		p = AppendVarInt(p, 2) // viewDistance
		p = append(p, 0, 0)    // reducedDebugInfo, enableRespawnScreen

	case protoVer <= 736: // 1.16 – 1.16.1
		p = append(p, 2)       // gamemode = 2
		p = append(p, 0xFF)    // previousGamemode = -1
		p = AppendVarInt(p, 1) // worldNames count
		p = appendMCString(p, "minecraft:overworld")
		p = append(p, encodeLegacyDimensionCodecNBT(protoVer, true)...)
		p = appendMCString(p, "minecraft:overworld") // dimension
		p = appendMCString(p, "minecraft:overworld") // worldName
		p = appendU64(p, 0)                          // hashedSeed
		p = append(p, 1)                             // maxPlayers
		p = AppendVarInt(p, 2)                       // viewDistance
		p = append(p, 0, 0, 0, 1)                    // reducedDebugInfo, enableRespawnScreen, isDebug, isFlat

	case protoVer <= 758: // 1.16.2 – 1.18.2
		p = append(p, 0)       // isHardcore = false
		p = append(p, 2)       // gamemode = 2
		p = append(p, 0xFF)    // previousGamemode = -1
		p = AppendVarInt(p, 1) // worldNames count
		p = appendMCString(p, "minecraft:overworld")
		p = append(p, encodeLegacyDimensionCodecNBT(protoVer, true)...)
		p = append(p, encodeInlineOverworldDimNBT(protoVer)...)
		p = appendMCString(p, "minecraft:overworld") // worldName
		p = appendU64(p, 0)                          // hashedSeed
		p = AppendVarInt(p, 1)                       // maxPlayers
		p = AppendVarInt(p, 2)                       // viewDistance
		if protoVer >= 757 {
			p = AppendVarInt(p, 2) // simulationDistance (1.18+)
		}
		p = append(p, 0, 0, 0, 1) // reducedDebugInfo, enableRespawnScreen, isDebug, isFlat

	case protoVer <= 763: // 1.19 – 1.20.1
		p = append(p, 0)       // isHardcore = false
		p = append(p, 2)       // gamemode = 2
		p = append(p, 0xFF)    // previousGamemode = -1
		p = AppendVarInt(p, 1) // worldNames count
		p = appendMCString(p, "minecraft:overworld")
		p = append(p, encodeLegacyDimensionCodecNBT(protoVer, true)...)
		p = appendMCString(p, "minecraft:overworld") // worldType
		p = appendMCString(p, "minecraft:overworld") // worldName
		p = appendU64(p, 0)                          // hashedSeed
		p = AppendVarInt(p, 1)                       // maxPlayers
		p = AppendVarInt(p, 2)                       // viewDistance
		p = AppendVarInt(p, 2)                       // simulationDistance
		p = append(p, 0, 0, 0, 1, 0)                 // reducedDebugInfo, enableRespawnScreen, isDebug, isFlat, hasDeathLocation
		if protoVer >= 763 {
			p = AppendVarInt(p, 0) // portalCooldown (1.20+)
		}

	case protoVer <= 765: // 1.20.2 – 1.20.4
		p = append(p, 0) // isHardcore = false
		p = AppendVarInt(p, 1)
		p = appendMCString(p, "minecraft:overworld")
		p = AppendVarInt(p, 1) // maxPlayers
		p = AppendVarInt(p, 2) // viewDistance
		p = AppendVarInt(p, 2) // simulationDistance
		p = append(p, 0, 0, 0) // reducedDebugInfo, enableRespawnScreen, doLimitedCrafting
		p = appendMCString(p, "minecraft:overworld")
		p = appendMCString(p, "minecraft:overworld")
		p = appendU64(p, 0)    // hashedSeed
		p = append(p, 2)       // gamemode = 2
		p = append(p, 0xFF)    // previousGamemode = -1
		p = append(p, 0, 1, 0) // isDebug=false, isFlat=true, hasDeathLocation=false
		p = AppendVarInt(p, 0) // portalCooldown

	default: // 1.20.5 – 26.3 (766+)
		p = append(p, 0) // isHardcore = false
		p = AppendVarInt(p, 1)
		p = appendMCString(p, "minecraft:overworld")
		p = AppendVarInt(p, 1) // maxPlayers
		p = AppendVarInt(p, 2) // viewDistance
		p = AppendVarInt(p, 2) // simulationDistance
		p = append(p, 0, 0, 0) // reducedDebugInfo, enableRespawnScreen, doLimitedCrafting
		p = AppendVarInt(p, 0) // dimensionType = 0 (minecraft:overworld)
		p = appendMCString(p, "minecraft:overworld")
		p = appendU64(p, 0) // hashedSeed
		p = append(p, 2)    // gamemode = 2 (Adventure)
		if spec.loginPrevGameModeOpt {
			p = append(p, 0x00) // Optional<GameType>.empty() in 26.3+
		} else {
			p = append(p, 0xFF) // nullable previousGamemode = -1
		}
		p = append(p, 0, 1, 0) // isDebug=false, isFlat=true, hasDeathLocation=false
		p = AppendVarInt(p, 0) // portalCooldown = 0
		if spec.loginHasSeaLevel {
			p = AppendVarInt(p, 63) // seaLevel
		}
		if spec.loginHasOnlineMode {
			p = append(p, 0) // onlineMode = false
		}
		p = append(p, 0) // enforcesSecureChat = false
	}

	return buildMCPacket(spec.playLogin, p)
}

func buildMCPlayerAbilitiesPacket(spec mcLimboProto) []byte {
	var p []byte
	var flags byte = 0x05 // Invulnerable (0x01) | Allow Flying (0x04)
	if !spec.sendChunks {
		flags = 0x07 // Invulnerable | Flying | Allow Flying (hover calmly in void when chunks are omitted)
	}
	p = append(p, flags)
	p = appendF32(p, 0.05)
	p = appendF32(p, 0.1)
	return buildMCPacket(spec.playAbilities, p)
}

func buildMCGameEventPacket(spec mcLimboProto, event uint8, value float32) []byte {
	var p []byte
	p = append(p, event)
	p = appendF32(p, value)
	return buildMCPacket(spec.playGameEvent, p)
}

func buildMCSetCenterChunkPacket(spec mcLimboProto, cx, cz int32) []byte {
	var p []byte
	p = AppendVarInt(p, cx)
	p = AppendVarInt(p, cz)
	return buildMCPacket(spec.playCenterChunk, p)
}

func buildMCChunkBatchStartPacket(spec mcLimboProto) []byte {
	return buildMCPacket(spec.playChunkBatchStart, nil)
}

func buildMCChunkBatchFinishedPacket(spec mcLimboProto, batchSize int32) []byte {
	return buildMCPacket(spec.playChunkBatchFinished, AppendVarInt(nil, batchSize))
}

func appendSingleValuedPalette(dst []byte, val int32, noDataLen bool) []byte {
	dst = append(dst, 0) // bitsPerEntry = 0
	dst = AppendVarInt(dst, val)
	if !noDataLen {
		dst = AppendVarInt(dst, 0) // empty long array
	}
	return dst
}

func buildMCLimboChunkPacket(spec mcLimboProto, cx, cz int32, withPlatform bool) []byte {
	var p []byte
	p = appendU32(p, uint32(cx))
	p = appendU32(p, uint32(cz))

	// Heightmaps
	if spec.chunkHeightmapsPrefixed {
		p = AppendVarInt(p, 1)  // 1 heightmap entry
		p = AppendVarInt(p, 4)  // MOTION_BLOCKING
		p = AppendVarInt(p, 37) // 37 longs
		for i := 0; i < 37; i++ {
			p = appendU64(p, 0)
		}
	} else if spec.chunkHeightmapsNamedNBT {
		p = append(p, encodeNBTEmptyHeightmapsNamed()...)
	} else {
		p = append(p, encodeNBTEmptyHeightmaps()...)
	}

	// Build 24 chunk sections (y = -64..319). Section 7 covers y = 48..63; local y=15 is world y=63.
	var chunkData []byte
	const platformSectionIdx = (63 - limboMinY) / 16 // 7
	for s := 0; s < limboSections; s++ {
		if withPlatform && s == platformSectionIdx {
			chunkData = appendU16(chunkData, 25) // 5x5 stone platform
			if spec.sectionHasFluidCount {
				chunkData = appendU16(chunkData, 0)
			}
			// Indirect paletted container: bits=4, palette=[0 (air), 1 (stone)], 256 longs.
			chunkData = append(chunkData, 4)
			chunkData = AppendVarInt(chunkData, 2)
			chunkData = AppendVarInt(chunkData, 0)
			chunkData = AppendVarInt(chunkData, 1)
			if !spec.palettedNoDataLen {
				chunkData = AppendVarInt(chunkData, 256)
			}
			const localY = 15
			var rowMask uint64
			for x := 6; x <= 10; x++ {
				rowMask |= uint64(1) << (x * 4)
			}
			for longIdx := 0; longIdx < 256; longIdx++ {
				z := longIdx & 0x0F
				y := longIdx >> 4
				if y == localY && z >= 6 && z <= 10 {
					chunkData = appendU64(chunkData, rowMask)
				} else {
					chunkData = appendU64(chunkData, 0)
				}
			}
		} else {
			chunkData = appendU16(chunkData, 0)
			if spec.sectionHasFluidCount {
				chunkData = appendU16(chunkData, 0)
			}
			chunkData = appendSingleValuedPalette(chunkData, 0, spec.palettedNoDataLen)
		}
		// Biomes: single-valued 0 (minecraft:plains)
		chunkData = appendSingleValuedPalette(chunkData, 0, spec.palettedNoDataLen)
	}

	p = AppendVarInt(p, int32(len(chunkData)))
	p = append(p, chunkData...)
	p = AppendVarInt(p, 0) // blockEntities count = 0

	if spec.lightHasTrustEdges {
		p = append(p, 1) // trustEdges = true (1.18 – 1.19.4)
	}

	// Light data (26 light sections total: 24 + 2 padding)
	if withPlatform {
		// Light section index = sectionIdx + 1. Platform is in section 7 (y=63), player stands at y=64 (section 8).
		// Illuminate light sections 8 and 9 with full sky light (0xFF).
		if spec.lightMasksByteArray {
			// BitSet.toByteArray() for (1<<8)|(1<<9) in little-endian bytes: [0x00, 0x03]
			p = AppendVarInt(p, 2)
			p = append(p, 0x00, 0x03)
			p = AppendVarInt(p, 0) // blockLightMask
			p = AppendVarInt(p, 0) // emptySkyLightMask
			p = AppendVarInt(p, 0) // emptyBlockLightMask
		} else {
			const skyMask = (uint64(1) << 8) | (uint64(1) << 9)
			p = AppendVarInt(p, 1)
			p = appendU64(p, skyMask)
			p = AppendVarInt(p, 0) // blockLightMask
			p = AppendVarInt(p, 0) // emptySkyLightMask
			p = AppendVarInt(p, 0) // emptyBlockLightMask
		}

		p = AppendVarInt(p, 2) // skyLight arrays
		for i := 0; i < 2; i++ {
			p = AppendVarInt(p, 2048)
			for j := 0; j < 2048; j++ {
				p = append(p, 0xFF)
			}
		}
		p = AppendVarInt(p, 0) // blockLight arrays
	} else {
		p = AppendVarInt(p, 0) // skyLightMask
		p = AppendVarInt(p, 0) // blockLightMask
		p = AppendVarInt(p, 0) // emptySkyLightMask
		p = AppendVarInt(p, 0) // emptyBlockLightMask
		p = AppendVarInt(p, 0) // skyLight arrays
		p = AppendVarInt(p, 0) // blockLight arrays
	}

	return buildMCPacket(spec.playChunk, p)
}

func buildMCSyncPositionPacket(spec mcLimboProto, x, y, z float64, yaw, pitch float32, teleportID int32) []byte {
	var p []byte
	if spec.posNewFormat {
		p = AppendVarInt(p, teleportID)
		p = appendF64(p, x)
		p = appendF64(p, y)
		p = appendF64(p, z)
		p = appendF64(p, 0) // dx
		p = appendF64(p, 0) // dy
		p = appendF64(p, 0) // dz
		p = appendF32(p, yaw)
		p = appendF32(p, pitch)
		p = appendU32(p, 0) // flags
	} else {
		p = appendF64(p, x)
		p = appendF64(p, y)
		p = appendF64(p, z)
		p = appendF32(p, yaw)
		p = appendF32(p, pitch)
		p = append(p, 0) // flags
		p = AppendVarInt(p, teleportID)
		if spec.posHasDismount {
			p = append(p, 0) // dismountVehicle = false (1.17 – 1.19.3)
		}
	}
	return buildMCPacket(spec.playPosC, p)
}

func buildMCChatPacket(spec mcLimboProto, nbtBytes []byte, jsonStr string, overlay bool) []byte {
	var p []byte
	switch spec.chatFmt {
	case chatLegacyNoSender:
		p = appendMCString(p, jsonStr)
		if overlay {
			p = append(p, 2) // game info / action bar
		} else {
			p = append(p, 0) // chat box
		}
	case chatLegacyWithSender:
		p = appendMCString(p, jsonStr)
		if overlay {
			p = append(p, 2)
		} else {
			p = append(p, 0)
		}
		var zeroUUID [16]byte
		p = append(p, zeroUUID[:]...)
	case chatSystem119VarInt:
		p = appendMCString(p, jsonStr)
		if overlay {
			p = AppendVarInt(p, 2) // minecraft:game_info
		} else {
			p = AppendVarInt(p, 1) // minecraft:system
		}
	case chatSystemJSONBool:
		p = appendMCString(p, jsonStr)
		if overlay {
			p = append(p, 1)
		} else {
			p = append(p, 0)
		}
	default: // chatSystemNBTBool
		p = make([]byte, 0, len(nbtBytes)+1)
		p = append(p, nbtBytes...)
		if overlay {
			p = append(p, 1)
		} else {
			p = append(p, 0)
		}
	}
	return buildMCPacket(spec.playSystemChat, p)
}

func buildMCKeepAlivePacket(packetID int32, id int64) []byte {
	var p []byte
	p = appendU64(p, uint64(id))
	return buildMCPacket(packetID, p)
}

func buildMCTransferPacket(spec mcLimboProto, host string, port int32) []byte {
	var p []byte
	p = appendMCString(p, host)
	p = AppendVarInt(p, port)
	return buildMCPacket(spec.playTransfer, p)
}

func buildMCDisconnectPacket(spec mcLimboProto, packetID int32, nbtBytes []byte, jsonStr string) []byte {
	if spec.disconnectUsesNBT {
		return buildMCPacket(packetID, nbtBytes)
	}
	return buildMCPacket(packetID, appendMCString(nil, jsonStr))
}

func sanitizeTransferTarget(
	serverAddr string,
	serverPort uint16,
	localAddr net.Addr,
	clientIP, detectedPublicIP string,
	fallbackPort int,
) (string, int32) {
	host := serverAddr
	if nul := strings.IndexByte(host, 0); nul != -1 {
		host = host[:nul]
	}
	host = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		host = pickVerifyIP(localAddr, clientIP, detectedPublicIP)
	}
	port := int32(serverPort)
	if port <= 0 {
		if fallbackPort > 0 {
			port = int32(fallbackPort)
		} else {
			port = int32(config.DefaultMinecraftPort)
		}
	}
	return host, port
}

type limboEventKind uint8

const (
	limboEventFell limboEventKind = iota + 1
	limboEventChat
)

type limboEvent struct {
	kind limboEventKind
}

func writeAllBytes(conn net.Conn, data []byte, timeout time.Duration) error {
	if timeout > 0 {
		_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	}
	_, err := conn.Write(data)
	if timeout > 0 {
		_ = conn.SetWriteDeadline(time.Time{})
	}
	return err
}

// serveLimbo runs an in-memory verification limbo session for supported 1.13–26.3 clients,
// sends the clickable verification URL in chat, and redirects (1.20.5+ Transfer) or prompts
// reconnect (1.13–1.20.4) once cleared.
func (p *MinecraftProxy) serveLimbo(
	ctx context.Context,
	conn net.Conn,
	br *bufio.Reader,
	cfg config.MinecraftConfig,
	protoVer int32,
	serverAddr string,
	serverPort uint16,
	username string,
	playerUUID [16]byte,
	clientIP, verifyURL string,
) {
	spec, ok := lookupLimboProto(protoVer)
	if !ok {
		p.sendDisconnect(conn, BuildVerifyDisconnectJSONForProtocol(verifyURL, username, protoVer))
		return
	}

	// 1. Login -> Configuration (1.20.2+) or direct Play (1.13–1.20.1)
	if err := writeAllBytes(conn, buildMCLoginSuccessPacket(spec, playerUUID, username), 5*time.Second); err != nil {
		p.logger.Debug("limbo failed to write Login Success", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
		return
	}
	if spec.hasConfigState {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			pid, _, _, err := ReadMCPacket(br, 65536)
			if err != nil {
				p.logger.Debug("limbo failed reading Login Ack", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
				return
			}
			if pid == mcLoginAckPacketID {
				break
			}
		}

		// 2. Configuration phase
		var cfgBurst []byte
		if spec.cfgUsesKnownPacks {
			var initCfg []byte
			initCfg = append(initCfg, buildMCUpdateEnabledFeaturesPacket(spec)...)
			initCfg = append(initCfg, buildMCKnownPacksPacket(spec)...)
			if err := writeAllBytes(conn, initCfg, 5*time.Second); err != nil {
				p.logger.Debug("limbo failed to write Known Packs", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
				return
			}
			for {
				pid, payload, _, err := ReadMCPacket(br, 65536)
				if err != nil {
					p.logger.Debug("limbo failed reading Configuration Known Packs", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
					return
				}
				if pid == spec.cfgKeepAliveS {
					continue
				}
				if pid == spec.cfgKnownPacksS {
					if !parseServerKnownPacksHasCore(payload) {
						p.logger.Debug("limbo client rejected minecraft:core known pack", "client_ip", clientIP, "username", username, "proto_ver", protoVer)
						msg := "Verification required before joining.\nOpen in your browser: " + verifyURL
						_ = writeAllBytes(conn, buildMCDisconnectPacket(spec, spec.cfgDisconnect, encodeNBTSimpleText(msg, "aqua", false), encodeJSONSimpleText(msg, "aqua", false)), 3*time.Second)
						closeConnGracefully(conn)
						return
					}
					break
				}
			}
			for _, rp := range buildMCRegistryDataPackets(protoVer, spec) {
				cfgBurst = append(cfgBurst, rp...)
			}
			cfgBurst = append(cfgBurst, buildMCUpdateTagsPacket(protoVer, spec)...)
		} else {
			// 1.20.2–1.20.4: single anonymous-NBT dimension codec packet, no Known Packs
			cfgBurst = append(cfgBurst, buildMCPacket(spec.cfgRegistry, encodeLegacyDimensionCodecNBT(protoVer, false))...)
		}

		cfgBurst = append(cfgBurst, buildMCPacket(spec.cfgFinishC, nil)...)
		if err := writeAllBytes(conn, cfgBurst, 5*time.Second); err != nil {
			p.logger.Debug("limbo failed writing registry burst", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
			return
		}

		for {
			pid, _, _, err := ReadMCPacket(br, 65536)
			if err != nil {
				p.logger.Debug("limbo failed reading Finish Configuration Ack", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
				return
			}
			if pid == spec.cfgKeepAliveS {
				continue
			}
			if pid == spec.cfgFinishS {
				break
			}
		}
		_ = conn.SetReadDeadline(time.Time{})
	}

	// 3. Play phase: spawn in in-memory limbo & send verification link in chat
	clearedCh, unsub := p.subscribeClearance(clientIP)
	defer unsub()

	verifyChatPkt := buildMCChatPacket(
		spec,
		encodeNBTVerifyChat(verifyURL, username, spec.modernTextEvents, spec.hasTransfer),
		encodeJSONVerifyChat(verifyURL, username, protoVer, spec.hasTransfer),
		false,
	)
	actionBarPkt := buildMCChatPacket(
		spec,
		encodeNBTSimpleText(limboActionBarText, "gold", false),
		encodeJSONSimpleText(limboActionBarText, "gold", false),
		true,
	)

	var playBurst []byte
	playBurst = append(playBurst, buildMCPlayLoginPacket(protoVer, spec)...)
	playBurst = append(playBurst, buildMCPlayerAbilitiesPacket(spec)...)
	if spec.sendGameEvent13 {
		playBurst = append(playBurst, buildMCGameEventPacket(spec, 13, 0)...)
	}
	if spec.sendChunks {
		playBurst = append(playBurst, buildMCSetCenterChunkPacket(spec, 0, 0)...)
		if spec.hasChunkBatch {
			playBurst = append(playBurst, buildMCChunkBatchStartPacket(spec)...)
		}
		for cx := int32(-1); cx <= 1; cx++ {
			for cz := int32(-1); cz <= 1; cz++ {
				playBurst = append(playBurst, buildMCLimboChunkPacket(spec, cx, cz, cx == 0 && cz == 0)...)
			}
		}
		if spec.hasChunkBatch {
			playBurst = append(playBurst, buildMCChunkBatchFinishedPacket(spec, 9)...)
		}
	}
	var teleportID int32 = 1
	playBurst = append(playBurst, buildMCSyncPositionPacket(spec, limboSpawnX, limboSpawnY, limboSpawnZ, 0, 0, teleportID)...)
	playBurst = append(playBurst, verifyChatPkt...)
	playBurst = append(playBurst, actionBarPkt...)

	if err := writeAllBytes(conn, playBurst, 5*time.Second); err != nil {
		p.logger.Debug("limbo failed writing initial Play burst", "client_ip", clientIP, "username", username, "proto_ver", protoVer, "error", err)
		return
	}

	completeAndRedirect := func() {
		completeChat := buildMCChatPacket(
			spec,
			encodeNBTVerifyCompleteChat(spec.hasTransfer),
			encodeJSONVerifyCompleteChat(spec.hasTransfer),
			false,
		)
		var out []byte
		out = append(out, completeChat...)
		if spec.hasTransfer {
			host, port := sanitizeTransferTarget(serverAddr, serverPort, conn.LocalAddr(), clientIP, p.detectedPublicIP, cfg.Port)
			p.markPendingTransfer(clientIP)
			out = append(out, buildMCTransferPacket(spec, host, port)...)
		} else {
			const doneMsg = "Verification complete!\n\nClick Reconnect / Join Server to enter."
			out = append(out, buildMCDisconnectPacket(spec, spec.playDisconnect, encodeNBTSimpleText(doneMsg, "green", true), encodeJSONSimpleText(doneMsg, "green", true))...)
		}
		_ = writeAllBytes(conn, out, 3*time.Second)
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}

	// Check immediately in case clearance completed during Login/Configuration.
	if p.gateStore != nil {
		if _, cleared, err := p.gateStore.IsCleared(ctx, "minecraft", clientIP); err == nil && cleared {
			completeAndRedirect()
			closeConnGracefully(conn)
			return
		}
	}

	events := make(chan limboEvent, 16)
	closedCh := make(chan struct{})
	go func() {
		defer close(closedCh)
		defer recoverConnPanic(p.logger, "minecraft-limbo", conn)
		for {
			pid, payload, _, err := ReadMCPacket(br, 65536)
			if err != nil {
				return
			}
			switch pid {
			case spec.playPosS, spec.playPosRotS:
				if len(payload) >= 24 {
					y := math.Float64frombits(binary.BigEndian.Uint64(payload[8:16]))
					if y < 40.0 {
						select {
						case events <- limboEvent{kind: limboEventFell}:
						default:
						}
					}
				}
			case spec.playChatS:
				select {
				case events <- limboEvent{kind: limboEventChat}:
				default:
				}
			}
		}
	}()

	ttl := time.Duration(cfg.ChallengeTTL) * time.Second
	if ttl < 60*time.Second {
		ttl = 60 * time.Second
	}
	sessionTimer := time.NewTimer(ttl)
	defer sessionTimer.Stop()
	pollTicker := time.NewTicker(500 * time.Millisecond)
	defer pollTicker.Stop()
	keepAliveTicker := time.NewTicker(10 * time.Second)
	defer keepAliveTicker.Stop()
	actionBarTicker := time.NewTicker(3 * time.Second)
	defer actionBarTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			const msg = "Server shutting down."
			_ = writeAllBytes(conn, buildMCDisconnectPacket(spec, spec.playDisconnect, encodeNBTSimpleText(msg, "red", false), encodeJSONSimpleText(msg, "red", false)), 2*time.Second)
			closeConnGracefully(conn)
			return
		case <-sessionTimer.C:
			const msg = "Verification link expired. Please reconnect to get a new link."
			_ = writeAllBytes(conn, buildMCDisconnectPacket(spec, spec.playDisconnect, encodeNBTSimpleText(msg, "red", false), encodeJSONSimpleText(msg, "red", false)), 2*time.Second)
			closeConnGracefully(conn)
			return
		case <-clearedCh:
			completeAndRedirect()
			waitForClientClose(closedCh)
			return
		case <-pollTicker.C:
			if p.gateStore != nil {
				if _, cleared, err := p.gateStore.IsCleared(ctx, "minecraft", clientIP); err == nil && cleared {
					completeAndRedirect()
					waitForClientClose(closedCh)
					return
				}
			}
		case <-keepAliveTicker.C:
			ka := buildMCKeepAlivePacket(spec.playKeepAliveC, time.Now().UnixMilli())
			if err := writeAllBytes(conn, ka, 3*time.Second); err != nil {
				return
			}
		case <-actionBarTicker.C:
			if err := writeAllBytes(conn, actionBarPkt, 3*time.Second); err != nil {
				return
			}
		case <-closedCh:
			return
		case ev := <-events:
			switch ev.kind {
			case limboEventFell:
				teleportID++
				tp := buildMCSyncPositionPacket(spec, limboSpawnX, limboSpawnY, limboSpawnZ, 0, 0, teleportID)
				if err := writeAllBytes(conn, tp, 3*time.Second); err != nil {
					return
				}
			case limboEventChat:
				if err := writeAllBytes(conn, verifyChatPkt, 3*time.Second); err != nil {
					return
				}
			}
		}
	}
}

func waitForClientClose(closedCh <-chan struct{}) {
	drainTimer := time.NewTimer(300 * time.Millisecond)
	defer drainTimer.Stop()
	select {
	case <-closedCh:
		return
	case <-drainTimer.C:
		return
	}
}

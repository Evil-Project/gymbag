package tcpguard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/store"
	"gymbag/internal/waf"
)

func buildMCLoginStartWithUUID(username string, uuid [16]byte) []byte {
	var payload []byte
	payload = AppendVarInt(payload, 0x00)
	payload = appendMCString(payload, username)
	payload = append(payload, uuid[:]...)
	var frame []byte
	frame = AppendVarInt(frame, int32(len(payload)))
	frame = append(frame, payload...)
	return frame
}

func buildMCPlayerPosPacket(pid int32, x, y, z float64, protoVer int32) []byte {
	var payload []byte
	payload = appendF64(payload, x)
	payload = appendF64(payload, y)
	payload = appendF64(payload, z)
	if protoVer >= 768 {
		payload = append(payload, 0x01) // MovementFlags
	} else {
		payload = append(payload, 0x01) // onGround
	}
	return buildMCPacket(pid, payload)
}

func buildMCServerKnownPacksPacket(versions []string) []byte {
	var payload []byte
	payload = AppendVarInt(payload, int32(len(versions)))
	for _, v := range versions {
		payload = appendMCString(payload, "minecraft")
		payload = appendMCString(payload, "core")
		payload = appendMCString(payload, v)
	}
	return buildMCPacket(mcCfgKnownPacksSPacketID, payload)
}

func readSyncPositionCoords(payload []byte, spec mcLimboProto) (x, y, z float64, teleportID int32, err error) {
	rest := payload
	if spec.posNewFormat {
		teleportID, rest, err = readVarIntBytes(rest)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		if len(rest) < 24 {
			return 0, 0, 0, 0, io.ErrUnexpectedEOF
		}
		x = math.Float64frombits(binary.BigEndian.Uint64(rest[0:8]))
		y = math.Float64frombits(binary.BigEndian.Uint64(rest[8:16]))
		z = math.Float64frombits(binary.BigEndian.Uint64(rest[16:24]))
		return x, y, z, teleportID, nil
	}
	if len(rest) < 33 {
		return 0, 0, 0, 0, io.ErrUnexpectedEOF
	}
	x = math.Float64frombits(binary.BigEndian.Uint64(rest[0:8]))
	y = math.Float64frombits(binary.BigEndian.Uint64(rest[8:16]))
	z = math.Float64frombits(binary.BigEndian.Uint64(rest[16:24]))
	var afterTP []byte
	teleportID, afterTP, err = readVarIntBytes(rest[33:])
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if spec.posHasDismount {
		if len(afterTP) != 1 || afterTP[0] != 0 {
			return 0, 0, 0, 0, fmt.Errorf("expected dismountVehicle=false trailing byte, got %x", afterTP)
		}
	} else if len(afterTP) != 0 {
		return 0, 0, 0, 0, fmt.Errorf("unexpected trailing bytes in position packet: %x", afterTP)
	}
	return x, y, z, teleportID, nil
}

func assertChunkPacketValid(t *testing.T, payload []byte, spec mcLimboProto) (cx, cz int32) {
	t.Helper()
	if len(payload) < 8 {
		t.Fatalf("chunk packet too short: %d", len(payload))
	}
	cx = int32(binary.BigEndian.Uint32(payload[0:4]))
	cz = int32(binary.BigEndian.Uint32(payload[4:8]))
	rest := payload[8:]

	if spec.chunkHeightmapsPrefixed {
		count, r2, err := readVarIntBytes(rest)
		if err != nil || count != 1 {
			t.Fatalf("expected 1 prefixed heightmap, count=%d err=%v", count, err)
		}
		hmType, r2, err := readVarIntBytes(r2)
		if err != nil || hmType != 4 {
			t.Fatalf("expected MOTION_BLOCKING (4), got %d err=%v", hmType, err)
		}
		longLen, r2, err := readVarIntBytes(r2)
		if err != nil || longLen != 37 || len(r2) < 37*8 {
			t.Fatalf("expected 37 heightmap longs, got %d len=%d err=%v", longLen, len(r2), err)
		}
		rest = r2[37*8:]
	} else if spec.chunkHeightmapsNamedNBT {
		nbtPrefix := encodeNBTEmptyHeightmapsNamed()
		if !bytes.HasPrefix(rest, nbtPrefix) {
			t.Fatalf("expected Named NBT heightmap prefix")
		}
		rest = rest[len(nbtPrefix):]
	} else {
		nbtPrefix := encodeNBTEmptyHeightmaps()
		if !bytes.HasPrefix(rest, nbtPrefix) {
			t.Fatalf("expected NBT heightmap prefix on proto <=769")
		}
		rest = rest[len(nbtPrefix):]
	}

	dataLen, rest, err := readVarIntBytes(rest)
	if err != nil || int(dataLen) > len(rest) || dataLen <= 0 {
		t.Fatalf("invalid chunkData length %d (remaining %d) err=%v", dataLen, len(rest), err)
	}
	chunkBuf := rest[:dataLen]
	rest = rest[dataLen:]

	// Verify section 7 blockCount == 25 on (0,0) and 0 elsewhere.
	cur := chunkBuf
	for s := 0; s < limboSections; s++ {
		if len(cur) < 2 {
			t.Fatalf("section %d truncated", s)
		}
		blockCount := int16(binary.BigEndian.Uint16(cur[:2]))
		cur = cur[2:]
		if spec.sectionHasFluidCount {
			if len(cur) < 2 {
				t.Fatalf("section %d fluidCount truncated", s)
			}
			cur = cur[2:]
		}
		wantBlocks := int16(0)
		if cx == 0 && cz == 0 && s == 7 {
			wantBlocks = 25
		}
		if blockCount != wantBlocks {
			t.Fatalf("chunk (%d,%d) section %d blockCount=%d, want %d", cx, cz, s, blockCount, wantBlocks)
		}

		// Parse blockStates paletted container
		bpe := cur[0]
		cur = cur[1:]
		if bpe == 0 {
			_, cur, err = readVarIntBytes(cur)
			if err != nil {
				t.Fatalf("section %d single block palette err=%v", s, err)
			}
			if !spec.palettedNoDataLen {
				dl, c2, err := readVarIntBytes(cur)
				if err != nil || dl != 0 {
					t.Fatalf("section %d expected 0 data len, got %d err=%v", s, dl, err)
				}
				cur = c2
			}
		} else {
			plen, c2, err := readVarIntBytes(cur)
			if err != nil || plen != 2 {
				t.Fatalf("section %d expected palette len 2, got %d err=%v", s, plen, err)
			}
			cur = c2
			for i := 0; i < int(plen); i++ {
				_, cur, err = readVarIntBytes(cur)
				if err != nil {
					t.Fatalf("section %d palette entry err=%v", s, err)
				}
			}
			if !spec.palettedNoDataLen {
				dl, c2, err := readVarIntBytes(cur)
				if err != nil || dl != 256 {
					t.Fatalf("section %d expected 256 longs, got %d err=%v", s, dl, err)
				}
				cur = c2
			}
			if len(cur) < 256*8 {
				t.Fatalf("section %d truncated longs", s)
			}
			cur = cur[256*8:]
		}

		// Parse biomes single-valued paletted container
		if cur[0] != 0 {
			t.Fatalf("section %d expected single-valued biome", s)
		}
		cur = cur[1:]
		_, cur, err = readVarIntBytes(cur)
		if err != nil {
			t.Fatalf("section %d biome val err=%v", s, err)
		}
		if !spec.palettedNoDataLen {
			dl, c2, err := readVarIntBytes(cur)
			if err != nil || dl != 0 {
				t.Fatalf("section %d expected biome data len 0, got %d err=%v", s, dl, err)
			}
			cur = c2
		}
	}
	if len(cur) != 0 {
		t.Fatalf("chunk (%d,%d) had %d trailing bytes in chunkData", cx, cz, len(cur))
	}

	beCount, rest, err := readVarIntBytes(rest)
	if err != nil || beCount != 0 {
		t.Fatalf("expected 0 block entities, got %d err=%v", beCount, err)
	}
	if spec.lightHasTrustEdges {
		if len(rest) < 1 || rest[0] != 1 {
			t.Fatalf("expected trustEdges=1 byte on chunk (%d,%d)", cx, cz)
		}
		rest = rest[1:]
	}
	skyMaskLen, rest, err := readVarIntBytes(rest)
	if err != nil {
		t.Fatalf("light skyMaskLen err=%v", err)
	}
	if cx == 0 && cz == 0 {
		if spec.lightMasksByteArray {
			if skyMaskLen != 2 || len(rest) < 2 || rest[0] != 0x00 || rest[1] != 0x03 {
				t.Fatalf("expected byte-array skyLight mask [0x00,0x03] on (0,0), got len=%d data=%x", skyMaskLen, rest[:min(2, len(rest))])
			}
		} else if skyMaskLen != 1 || len(rest) < 8 || binary.BigEndian.Uint64(rest[:8]) != 0x0300 {
			t.Fatalf("expected long-array skyLight mask 0x0300 on (0,0), got len=%d", skyMaskLen)
		}
	}
	return cx, cz
}

func newTestLimboEnv(t *testing.T, portal *VerifyPortal, upstreamFn func(net.Conn)) (*MinecraftProxy, *store.MemoryStore) {
	t.Helper()
	st := store.NewMemoryStore()
	challenges := waf.NewChallengeService(st, 1, 300)
	if portal == nil {
		portal = NewVerifyPortal(st, challenges, nil, nil)
	}

	mcCfg := config.DefaultMinecraftConfig()
	mcCfg.Enabled = true
	mcCfg.Port = 25565
	mcCfg.Upstream = "127.0.0.1:45565"
	mcCfg.Difficulty = 1
	mcCfg.VerifyLevel = config.VerifyLevelAlways

	proxy := NewMinecraftProxy(mcCfg, config.VerifyServerConfig{}, nil, "verify", st, st, nil, "203.0.113.200", nil)
	if portal != nil {
		portal.SetOnCleared(func(service, clientIP string) {
			if service == "minecraft" {
				proxy.NotifyCleared(clientIP)
			}
		})
	}
	proxy.dialer = func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			if upstreamFn != nil {
				upstreamFn(c2)
				return
			}
			rd := bufio.NewReader(c2)
			pid, payload, _, err := ReadMCPacket(rd, 4096)
			if err != nil || pid != 0x00 {
				return
			}
			_, rest, _ := readVarIntBytes(payload)
			_, rest, _ = ReadMCString(rest)
			nextState, _, _ := readVarIntBytes(rest[2:])
			lpid, lpay, _, err := ReadMCPacket(rd, 4096)
			if err != nil || lpid != 0x00 {
				return
			}
			user, _, _ := ReadMCString(lpay)
			_, _ = io.WriteString(c2, fmt.Sprintf("UPSTREAM_OK:ns=%d:user=%s", nextState, user))
		}()
		return c1, nil
	}
	return proxy, st
}

func containsTestEntry(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func parseUpdateTagsPayload(t *testing.T, pay []byte) map[string]map[string][]int32 {
	t.Helper()
	regCount, rest, err := readVarIntBytes(pay)
	if err != nil || regCount <= 0 {
		t.Fatalf("update_tags invalid registry count %d err=%v", regCount, err)
	}
	out := make(map[string]map[string][]int32, regCount)
	for i := int32(0); i < regCount; i++ {
		var regID string
		regID, rest, err = ReadMCString(rest)
		if err != nil {
			t.Fatalf("update_tags regID #%d err=%v", i, err)
		}
		var tagCount int32
		tagCount, rest, err = readVarIntBytes(rest)
		if err != nil || tagCount < 0 {
			t.Fatalf("update_tags %s invalid tagCount %d err=%v", regID, tagCount, err)
		}
		tags := make(map[string][]int32, tagCount)
		for j := int32(0); j < tagCount; j++ {
			var tagName string
			tagName, rest, err = ReadMCString(rest)
			if err != nil {
				t.Fatalf("update_tags %s tag #%d name err=%v", regID, j, err)
			}
			var idCount int32
			idCount, rest, err = readVarIntBytes(rest)
			if err != nil || idCount < 0 {
				t.Fatalf("update_tags %s/%s invalid idCount %d err=%v", regID, tagName, idCount, err)
			}
			ids := make([]int32, 0, idCount)
			for k := int32(0); k < idCount; k++ {
				var id int32
				id, rest, err = readVarIntBytes(rest)
				if err != nil {
					t.Fatalf("update_tags %s/%s id #%d err=%v", regID, tagName, k, err)
				}
				ids = append(ids, id)
			}
			tags[tagName] = ids
		}
		out[regID] = tags
	}
	if len(rest) != 0 {
		t.Fatalf("update_tags unexpected %d trailing bytes", len(rest))
	}
	return out
}

func TestMinecraftLimboEndToEndAndTransferRedirect(t *testing.T) {
	// Ensure zero world files are ever saved to disk.
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	versions := []struct {
		name  string
		proto int32
	}{
		{"1.20.5", 766},
		{"1.21.1", 767},
		{"1.21.3", 768},
		{"1.21.4", 769},
		{"1.21.5", 770},
		{"1.21.6", 771},
		{"1.21.9", 773},
		{"1.21.11", 774},
		{"26.1", 775},
		{"26.2", 776},
		{"26.3", 777},
	}

	for _, tc := range versions {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			st := store.NewMemoryStore()
			challenges := waf.NewChallengeService(st, 1, 300)
			portal := NewVerifyPortal(st, challenges, nil, nil)
			proxy, _ := newTestLimboEnv(t, nil, nil)
			proxy.gateStore = st
			proxy.rateCounter = st
			proxy.UpdateConfig(proxy.cfg, proxy.verifyCfg, nil, "verify")
			portal.SetOnCleared(func(service, clientIP string) {
				if service == "minecraft" {
					proxy.NotifyCleared(clientIP)
				}
			})

			spec, ok := lookupLimboProto(tc.proto)
			if !ok {
				t.Fatalf("missing proto %d", tc.proto)
			}

			clientIP := "198.51.100.42"
			cClient, cServer := net.Pipe()
			wrapped := &addrConn{
				Conn:   cServer,
				local:  mustTCPAddr("203.0.113.200", 25565),
				remote: mustTCPAddr(clientIP, 55123),
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				proxy.HandleConn(ctx, wrapped)
			}()

			// Handshake + Login Start
			_, _ = cClient.Write(buildMCHandshakePacket(tc.proto, "mc.example.com", 25565, 2))
			_, _ = cClient.Write(buildMCLoginStartWithUUID("LimboPlayer", offlineUUID("LimboPlayer")))

			rd := bufio.NewReader(cClient)
			_ = cClient.SetReadDeadline(time.Now().Add(3 * time.Second))

			// 1. Login Success
			pid, pay, _, err := ReadMCPacket(rd, 65536)
			if err != nil || pid != mcLoginSuccessPacketID {
				t.Fatalf("expected Login Success (0x02), got pid=0x%x err=%v", pid, err)
			}
			if len(pay) < 16 {
				t.Fatalf("login success payload too short: %d", len(pay))
			}
			uname, rest, err := ReadMCString(pay[16:])
			if err != nil || uname != "LimboPlayer" {
				t.Fatalf("login success username=%q err=%v", uname, err)
			}
			propCount, rest, err := readVarIntBytes(rest)
			if err != nil || propCount != 0 {
				t.Fatalf("expected 0 properties, got %d err=%v", propCount, err)
			}
			if spec.loginSuccessHasStrictErr {
				if len(rest) != 1 || rest[0] != 0 {
					t.Fatalf("expected strictErrorHandling=false byte on proto %d, got %x", tc.proto, rest)
				}
			} else if spec.loginSuccessHasSessionID {
				if len(rest) != 16 {
					t.Fatalf("expected 16-byte sessionId on proto %d, got %d bytes (%x)", tc.proto, len(rest), rest)
				}
				if (rest[6]>>4) != 4 || (rest[8]&0xC0) != 0x80 {
					t.Fatalf("expected UUIDv4 sessionId on proto %d, got %x", tc.proto, rest)
				}
			} else if len(rest) != 0 {
				t.Fatalf("unexpected trailing bytes in Login Success on proto %d: %x", tc.proto, rest)
			}

			// 2. Login Acknowledged -> Configuration
			_, _ = cClient.Write(buildMCPacket(mcLoginAckPacketID, nil))

			// Expect Update Enabled Features (["minecraft:vanilla"]) before Select Known Packs
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.cfgEnabledFeatures {
				t.Fatalf("expected Update Enabled Features (0x%x), got pid=0x%x err=%v", spec.cfgEnabledFeatures, pid, err)
			}
			featCount, featRest, err := readVarIntBytes(pay)
			if err != nil || featCount != 1 {
				t.Fatalf("expected 1 enabled feature, got %d err=%v", featCount, err)
			}
			featName, featRest, err := ReadMCString(featRest)
			if err != nil || featName != "minecraft:vanilla" || len(featRest) != 0 {
				t.Fatalf("unexpected enabled feature %q trailing=%x err=%v", featName, featRest, err)
			}

			// Expect Select Known Packs
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.cfgKnownPacksC {
				t.Fatalf("expected Select Known Packs (0x%x), got pid=0x%x err=%v", spec.cfgKnownPacksC, pid, err)
			}
			if !parseServerKnownPacksHasCore(pay) {
				t.Fatalf("server known packs missing minecraft:core")
			}

			// Simulate client sending Client Information (0x00) before Known Packs (0x07)
			_, _ = cClient.Write(buildMCPacket(0x00, []byte{0x05, 'e', 'n', '_', 'u', 's'}))
			_, _ = cClient.Write(buildMCPacket(spec.cfgKnownPacksS, func() []byte {
				var p []byte
				p = AppendVarInt(p, 1)
				p = appendMCString(p, "minecraft")
				p = appendMCString(p, "core")
				p = appendMCString(p, spec.knownPackVersions[0])
				return p
			}()))

			// Expect Registry Data packets, Update Tags, then Finish Configuration
			seenRegistries := make(map[string]bool)
			seenRegistryEntries := make(map[string][]string)
			var parsedTags map[string]map[string][]int32
			seenUpdateTags := false
			for {
				pid, pay, _, err = ReadMCPacket(rd, 131072)
				if err != nil {
					t.Fatalf("reading config packets: %v", err)
				}
				if pid == spec.cfgFinishC {
					break
				}
				if pid == spec.cfgUpdateTags {
					parsedTags = parseUpdateTagsPayload(t, pay)
					seenUpdateTags = true
					continue
				}
				if pid != spec.cfgRegistry {
					t.Fatalf("unexpected config packet pid=0x%x", pid)
				}
				regID, regRest, err := ReadMCString(pay)
				if err != nil {
					t.Fatal(err)
				}
				seenRegistries[regID] = true
				entryCount, regRest, err := readVarIntBytes(regRest)
				if err != nil || entryCount <= 0 {
					t.Fatalf("registry %s invalid entryCount=%d err=%v", regID, entryCount, err)
				}
				entries := make([]string, 0, entryCount)
				for i := int32(0); i < entryCount; i++ {
					var entryID string
					entryID, regRest, err = ReadMCString(regRest)
					if err != nil || len(regRest) < 1 || regRest[0] != 0x00 {
						t.Fatalf("registry %s expected hasData=false, err=%v", regID, err)
					}
					entries = append(entries, entryID)
					regRest = regRest[1:]
				}
				seenRegistryEntries[regID] = entries
			}
			if !seenUpdateTags {
				t.Fatalf("proto %d missing Update Tags packet", tc.proto)
			}
			for _, reqTagReg := range []string{"minecraft:block", "minecraft:item", "minecraft:damage_type", "minecraft:worldgen/biome"} {
				if _, ok := parsedTags[reqTagReg]; !ok {
					t.Fatalf("proto %d update_tags missing %s", tc.proto, reqTagReg)
				}
			}
			if _, ok := parsedTags["minecraft:block"]["minecraft:infiniburn_overworld"]; !ok {
				t.Fatalf("proto %d missing minecraft:infiniburn_overworld block tag", tc.proto)
			}
			if _, ok := parsedTags["minecraft:block"]["minecraft:turns_into_farmland"]; !ok {
				t.Fatalf("proto %d missing minecraft:turns_into_farmland block tag", tc.proto)
			}
			if _, ok := parsedTags["minecraft:damage_type"]["minecraft:is_fire"]; !ok {
				t.Fatalf("proto %d missing minecraft:is_fire damage_type tag", tc.proto)
			}
			if _, ok := parsedTags["minecraft:damage_type"]["minecraft:bypasses_shield"]; !ok {
				t.Fatalf("proto %d missing minecraft:bypasses_shield damage_type tag", tc.proto)
			}
			if _, ok := parsedTags["minecraft:item"]["minecraft:sulfur_cube_archetype/sticky"]; !ok {
				t.Fatalf("proto %d missing minecraft:sulfur_cube_archetype/sticky item tag", tc.proto)
			}
			if !seenRegistries["minecraft:dimension_type"] || !seenRegistries["minecraft:worldgen/biome"] || !seenRegistries["minecraft:chat_type"] {
				t.Fatalf("missing core registries: %v", seenRegistries)
			}
			biomes := seenRegistryEntries["minecraft:worldgen/biome"]
			if len(biomes) < 2 || biomes[0] != "minecraft:plains" || !containsTestEntry(biomes, "minecraft:taiga") {
				t.Fatalf("proto %d unexpected biomes %v (want plains at 0 and taiga)", tc.proto, biomes)
			}
			if tc.proto >= 767 {
				if _, ok := parsedTags["minecraft:painting_variant"]["minecraft:placeable"]; !ok {
					t.Fatalf("proto %d missing painting_variant/placeable tag", tc.proto)
				}
			}
			if tc.proto >= 770 {
				if got := len(seenRegistryEntries["minecraft:chicken_variant"]); got != 3 {
					t.Fatalf("proto %d expected 3 chicken_variant entries, got %d", tc.proto, got)
				}
			}
			if tc.proto >= 771 {
				if !seenRegistries["minecraft:dialog"] {
					t.Fatalf("proto %d missing minecraft:dialog registry", tc.proto)
				}
				if _, ok := parsedTags["minecraft:dialog"]["minecraft:pause_screen_additions"]; !ok {
					t.Fatalf("proto %d missing dialog/pause_screen_additions tag", tc.proto)
				}
			}
			if tc.proto >= 774 {
				if !seenRegistries["minecraft:timeline"] {
					t.Fatalf("proto %d missing minecraft:timeline registry", tc.proto)
				}
				for _, tl := range []string{"minecraft:day", "minecraft:moon", "minecraft:villager_schedule", "minecraft:early_game"} {
					if !containsTestEntry(seenRegistryEntries["minecraft:timeline"], tl) {
						t.Fatalf("proto %d missing timeline %s in %v", tc.proto, tl, seenRegistryEntries["minecraft:timeline"])
					}
				}
				if _, ok := parsedTags["minecraft:timeline"]["minecraft:in_overworld"]; !ok {
					t.Fatalf("proto %d missing timeline/in_overworld tag", tc.proto)
				}
				if !containsTestEntry(seenRegistryEntries["minecraft:damage_type"], "minecraft:spear") {
					t.Fatalf("proto %d missing minecraft:spear damage_type", tc.proto)
				}
			}
			if tc.proto >= 775 {
				if got := len(seenRegistryEntries["minecraft:world_clock"]); got != 2 {
					t.Fatalf("proto %d expected 2 world_clock entries, got %d", tc.proto, got)
				}
				if got := len(seenRegistryEntries["minecraft:trim_material"]); got != 11 {
					t.Fatalf("proto %d expected 11 trim_material entries, got %d", tc.proto, got)
				}
				if got := len(seenRegistryEntries["minecraft:instrument"]); got != 8 {
					t.Fatalf("proto %d expected 8 instrument entries, got %d", tc.proto, got)
				}
				wantJukebox := 21
				if tc.proto >= 776 {
					wantJukebox = 22
				}
				if got := len(seenRegistryEntries["minecraft:jukebox_song"]); got != wantJukebox {
					t.Fatalf("proto %d expected %d jukebox_song entries, got %d", tc.proto, wantJukebox, got)
				}
				for _, tr := range []string{"minecraft:banner_pattern", "minecraft:enchantment", "minecraft:instrument", "minecraft:potion"} {
					if _, ok := parsedTags[tr]; !ok {
						t.Fatalf("proto %d missing %s tag registry", tc.proto, tr)
					}
				}
			}
			if tc.proto >= 776 {
				if !containsTestEntry(seenRegistryEntries["minecraft:damage_type"], "minecraft:sulfur_cube_hot") {
					t.Fatalf("proto %d missing minecraft:sulfur_cube_hot damage_type", tc.proto)
				}
				if !containsTestEntry(seenRegistryEntries["minecraft:jukebox_song"], "minecraft:bounce") {
					t.Fatalf("proto %d missing minecraft:bounce jukebox_song", tc.proto)
				}
				if got := len(seenRegistryEntries["minecraft:sulfur_cube_archetype"]); got != 12 {
					t.Fatalf("proto %d expected 12 sulfur_cube_archetype entries, got %d", tc.proto, got)
				}
			}
			if tc.proto >= 777 {
				if spec.cfgEnabledFeatures != 0x0D || spec.cfgUpdateTags != 0x0E || spec.cfgKnownPacksC != 0x0F {
					t.Fatalf("proto 777 config packet IDs mismatch: features=0x%x tags=0x%x knownPacks=0x%x", spec.cfgEnabledFeatures, spec.cfgUpdateTags, spec.cfgKnownPacksC)
				}
				if got := len(seenRegistryEntries["minecraft:decorated_pot_pattern"]); got != 23 {
					t.Fatalf("proto 777 expected 23 decorated_pot_pattern entries, got %d", got)
				}
				if got := len(seenRegistryEntries["minecraft:block_transformer"]); got != 3 {
					t.Fatalf("proto 777 expected 3 block_transformer entries, got %d", got)
				}
				if got := len(seenRegistryEntries["minecraft:worldgen/block_state_provider"]); got != 8 {
					t.Fatalf("proto 777 expected 8 block_state_provider entries, got %d", got)
				}
			}

			// 3. Acknowledge Finish Configuration -> Play
			_, _ = cClient.Write(buildMCPacket(spec.cfgFinishS, nil))

			// Expect Play Login, Abilities, Game Event (13), Set Center Chunk, ChunkBatchStart, 9 Chunks, ChunkBatchFinished(9), Sync Pos, Verify Chat, Action Bar
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playLogin {
				t.Fatalf("expected Play Login (0x%x), got 0x%x err=%v", spec.playLogin, pid, err)
			}
			if tc.proto >= 777 {
				// 26.3: previousGameType=0x00, isDebug=0, isFlat=1, hasDeathLoc=0, portalCooldown=0, seaLevel=63, onlineMode=0, enforcesSecureChat=0
				wantTail := []byte{0x00, 0x00, 0x01, 0x00, 0x00, 63, 0x00, 0x00}
				if !bytes.HasSuffix(pay, wantTail) {
					t.Fatalf("proto 777 Play Login tail mismatch: got %x, want suffix %x", pay[max(0, len(pay)-10):], wantTail)
				}
			} else if tc.proto == 776 {
				// 26.2: previousGameType=0xFF, isDebug=0, isFlat=1, hasDeathLoc=0, portalCooldown=0, seaLevel=63, onlineMode=0, enforcesSecureChat=0
				wantTail := []byte{0xFF, 0x00, 0x01, 0x00, 0x00, 63, 0x00, 0x00}
				if !bytes.HasSuffix(pay, wantTail) {
					t.Fatalf("proto 776 Play Login tail mismatch: got %x, want suffix %x", pay[max(0, len(pay)-10):], wantTail)
				}
			}
			pid, _, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playAbilities {
				t.Fatalf("expected Abilities (0x%x), got 0x%x err=%v", spec.playAbilities, pid, err)
			}
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playGameEvent || len(pay) < 5 || pay[0] != 13 {
				t.Fatalf("expected Game Event 13 (0x%x), got 0x%x err=%v", spec.playGameEvent, pid, err)
			}
			pid, _, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playCenterChunk {
				t.Fatalf("expected Set Center Chunk (0x%x), got 0x%x err=%v", spec.playCenterChunk, pid, err)
			}
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playChunkBatchStart || len(pay) != 0 {
				t.Fatalf("expected Chunk Batch Start (0x%x), got 0x%x len=%d err=%v", spec.playChunkBatchStart, pid, len(pay), err)
			}

			seenCenterChunk := false
			for i := 0; i < 9; i++ {
				pid, pay, _, err = ReadMCPacket(rd, 65536)
				if err != nil || pid != spec.playChunk {
					t.Fatalf("expected Chunk #%d (0x%x), got 0x%x err=%v", i, spec.playChunk, pid, err)
				}
				cx, cz := assertChunkPacketValid(t, pay, spec)
				if cx == 0 && cz == 0 {
					seenCenterChunk = true
				}
			}
			if !seenCenterChunk {
				t.Fatalf("missing center chunk (0,0)")
			}
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playChunkBatchFinished {
				t.Fatalf("expected Chunk Batch Finished (0x%x), got 0x%x err=%v", spec.playChunkBatchFinished, pid, err)
			}
			batchCount, _, err := readVarIntBytes(pay)
			if err != nil || batchCount != 9 {
				t.Fatalf("expected Chunk Batch Finished size 9, got %d err=%v", batchCount, err)
			}

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playPosC {
				t.Fatalf("expected Sync Pos (0x%x), got 0x%x err=%v", spec.playPosC, pid, err)
			}
			x, y, z, tpID, err := readSyncPositionCoords(pay, spec)
			if err != nil || x != limboSpawnX || y != limboSpawnY || z != limboSpawnZ || tpID != 1 {
				t.Fatalf("unexpected spawn coords (%v,%v,%v) tp=%d err=%v", x, y, z, tpID, err)
			}

			// Verify chat link
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat {
				t.Fatalf("expected Verify System Chat (0x%x), got 0x%x err=%v", spec.playSystemChat, pid, err)
			}
			if pay[len(pay)-1] != 0 {
				t.Fatalf("expected overlay=false on chat link")
			}
			if spec.modernTextEvents {
				if !bytes.Contains(pay, []byte("click_event")) || bytes.Contains(pay, []byte("clickEvent")) {
					t.Fatalf("expected modern click_event NBT on proto %d", tc.proto)
				}
			} else {
				if !bytes.Contains(pay, []byte("clickEvent")) || bytes.Contains(pay, []byte("click_event")) {
					t.Fatalf("expected legacy clickEvent NBT on proto %d", tc.proto)
				}
			}
			linkMatch := regexp.MustCompile(`https://203\.0\.113\.200:8443/v/[A-Za-z0-9]+`).Find(pay)
			if len(linkMatch) == 0 {
				t.Fatalf("missing verify URL in system chat NBT")
			}
			verifyURL := string(linkMatch)

			// Action bar hint
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat || pay[len(pay)-1] != 1 {
				t.Fatalf("expected Action Bar System Chat (overlay=1), got 0x%x err=%v", pid, err)
			}

			// 4. Void fall rescue: send y=30.0 -> server teleports back to spawn
			_, _ = cClient.Write(buildMCPlayerPosPacket(spec.playPosS, 8.5, 30.0, 8.5, tc.proto))
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playPosC {
				t.Fatalf("expected void-rescue Sync Pos, got 0x%x err=%v", pid, err)
			}
			_, y, _, tpID, err = readSyncPositionCoords(pay, spec)
			if err != nil || y != limboSpawnY || tpID != 2 {
				t.Fatalf("expected void rescue y=%v tp=2, got y=%v tp=%d err=%v", limboSpawnY, y, tpID, err)
			}

			// 5. Chat re-prompt: send chat message -> server re-sends verify link
			_, _ = cClient.Write(buildMCPacket(spec.playChatS, appendMCString(nil, "help")))
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat || !bytes.Contains(pay, []byte(verifyURL)) {
				t.Fatalf("expected re-sent verify chat link, got pid=0x%x err=%v", pid, err)
			}

			// 6. Complete browser verification -> instant completion chat + Transfer packet!
			solvePortalVerifyLink(t, portal, verifyURL, clientIP)

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat || !bytes.Contains(pay, []byte("Redirecting you to the server")) {
				t.Fatalf("expected completion system chat, got pid=0x%x err=%v", pid, err)
			}
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playTransfer {
				t.Fatalf("expected Transfer packet (0x%x), got 0x%x err=%v", spec.playTransfer, pid, err)
			}
			trHost, trRest, err := ReadMCString(pay)
			if err != nil {
				t.Fatal(err)
			}
			trPort, _, err := readVarIntBytes(trRest)
			if err != nil || trHost != "mc.example.com" || trPort != 25565 {
				t.Fatalf("unexpected Transfer target (%q, %d) err=%v", trHost, trPort, err)
			}

			_ = cClient.Close()
			<-done

			// 7. Client follows Transfer by connecting with nextState=3 -> proxy rewrites to 2 for upstream!
			cClient2, cServer2 := net.Pipe()
			wrapped2 := &addrConn{
				Conn:   cServer2,
				local:  mustTCPAddr("203.0.113.200", 25565),
				remote: mustTCPAddr(clientIP, 55124),
			}
			done2 := make(chan struct{})
			go func() {
				defer close(done2)
				proxy.HandleConn(ctx, wrapped2)
			}()
			_, _ = cClient2.Write(buildMCHandshakePacket(tc.proto, "mc.example.com", 25565, 3))
			_, _ = cClient2.Write(buildMCLoginStartWithUUID("LimboPlayer", offlineUUID("LimboPlayer")))
			_ = cClient2.SetReadDeadline(time.Now().Add(2 * time.Second))
			upOut, _ := io.ReadAll(cClient2)
			_ = cClient2.Close()
			<-done2

			if string(upOut) != "UPSTREAM_OK:ns=2:user=LimboPlayer" {
				t.Fatalf("expected upstream to receive rewritten nextState=2, got %q", string(upOut))
			}
		})
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected zero disk files in working directory, found %v", entries)
	}
}

func TestMinecraftLimboTransferSanitizesForgeSuffix(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := store.NewMemoryStore()
	challenges := waf.NewChallengeService(st, 1, 300)
	portal := NewVerifyPortal(st, challenges, nil, nil)
	proxy, _ := newTestLimboEnv(t, nil, nil)
	proxy.gateStore = st
	proxy.rateCounter = st
	proxy.UpdateConfig(proxy.cfg, proxy.verifyCfg, nil, "verify")
	portal.SetOnCleared(func(service, clientIP string) {
		if service == "minecraft" {
			proxy.NotifyCleared(clientIP)
		}
	})

	spec, _ := lookupLimboProto(770)
	clientIP := "198.51.100.77"
	cClient, cServer := net.Pipe()
	wrapped := &addrConn{
		Conn:   cServer,
		local:  mustTCPAddr("203.0.113.200", 25565),
		remote: mustTCPAddr(clientIP, 55001),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		proxy.HandleConn(ctx, wrapped)
	}()

	_, _ = cClient.Write(buildMCHandshakePacket(770, "play.example.com\x00FML3\x00", 25565, 2))
	_, _ = cClient.Write(buildMCLoginStartWithUUID("ForgeUser", offlineUUID("ForgeUser")))

	rd := bufio.NewReader(cClient)
	_ = cClient.SetReadDeadline(time.Now().Add(3 * time.Second))

	_, _, _, _ = ReadMCPacket(rd, 65536) // Login Success
	_, _ = cClient.Write(buildMCPacket(mcLoginAckPacketID, nil))
	_, _, _, _ = ReadMCPacket(rd, 65536) // Update Enabled Features
	_, _, _, _ = ReadMCPacket(rd, 65536) // Known Packs
	_, _ = cClient.Write(buildMCServerKnownPacksPacket(spec.knownPackVersions))
	for {
		pid, _, _, err := ReadMCPacket(rd, 131072)
		if err != nil {
			t.Fatal(err)
		}
		if pid == mcCfgFinishCPacketID {
			break
		}
	}
	_, _ = cClient.Write(buildMCPacket(mcCfgFinishSPacketID, nil))

	var verifyURL string
	for i := 0; i < 20; i++ {
		pid, pay, _, err := ReadMCPacket(rd, 65536)
		if err != nil {
			t.Fatal(err)
		}
		if pid == spec.playSystemChat {
			if m := regexp.MustCompile(`https://203\.0\.113\.200:8443/v/[A-Za-z0-9]+`).Find(pay); len(m) > 0 {
				verifyURL = string(m)
				break
			}
		}
	}
	if verifyURL == "" {
		t.Fatalf("did not receive verify URL")
	}
	// Drain action bar
	_, _, _, _ = ReadMCPacket(rd, 65536)

	solvePortalVerifyLink(t, portal, verifyURL, clientIP)

	_, _, _, _ = ReadMCPacket(rd, 65536) // completion chat
	pid, pay, _, err := ReadMCPacket(rd, 65536)
	if err != nil || pid != spec.playTransfer {
		t.Fatalf("expected Transfer packet, got pid=0x%x err=%v", pid, err)
	}
	host, _, err := ReadMCString(pay)
	if err != nil || host != "play.example.com" {
		t.Fatalf("expected sanitized Transfer host play.example.com, got %q err=%v", host, err)
	}
	_ = cClient.Close()
	<-done
}

func TestMinecraftLimboFallbacks(t *testing.T) {
	ctx := context.Background()

	t.Run("unsupported_versions_disconnect", func(t *testing.T) {
		for _, proto := range []int32{340, 999} {
			proxy, _ := newTestLimboEnv(t, nil, nil)
			cClient, cServer := net.Pipe()
			wrapped := &addrConn{
				Conn:   cServer,
				local:  mustTCPAddr("203.0.113.200", 25565),
				remote: mustTCPAddr("198.51.100.10", 55000),
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				proxy.HandleConn(ctx, wrapped)
			}()
			_, _ = cClient.Write(buildMCHandshakePacket(proto, "mc.example.com", 25565, 2))
			_, _ = cClient.Write(buildMCLoginStartPacket("LegacyPlayer"))

			_ = cClient.SetReadDeadline(time.Now().Add(2 * time.Second))
			pid, pay, _, err := ReadMCPacket(bufio.NewReader(cClient), 16384)
			_ = cClient.Close()
			<-done
			if err != nil || pid != 0x00 {
				t.Fatalf("proto %d expected Login Disconnect (0x00), got pid=0x%x err=%v", proto, pid, err)
			}
			msg, _, err := ReadMCString(pay)
			if err != nil || !strings.Contains(msg, "https://203.0.113.200:8443/v/") {
				t.Fatalf("proto %d missing verify URL in disconnect: %q err=%v", proto, msg, err)
			}
		}
	})

	t.Run("rejected_known_packs_config_disconnect", func(t *testing.T) {
		proxy, _ := newTestLimboEnv(t, nil, nil)
		cClient, cServer := net.Pipe()
		wrapped := &addrConn{
			Conn:   cServer,
			local:  mustTCPAddr("203.0.113.200", 25565),
			remote: mustTCPAddr("198.51.100.11", 55000),
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			proxy.HandleConn(ctx, wrapped)
		}()
		_, _ = cClient.Write(buildMCHandshakePacket(770, "mc.example.com", 25565, 2))
		_, _ = cClient.Write(buildMCLoginStartWithUUID("NoCore", offlineUUID("NoCore")))

		rd := bufio.NewReader(cClient)
		_ = cClient.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, _, _ = ReadMCPacket(rd, 65536) // Login Success
		_, _ = cClient.Write(buildMCPacket(mcLoginAckPacketID, nil))
		_, _, _, _ = ReadMCPacket(rd, 65536) // Update Enabled Features
		_, _, _, _ = ReadMCPacket(rd, 65536) // Known Packs
		// Pipeline Client Information before Known Packs to verify pipelined client bytes are drained cleanly.
		_, _ = cClient.Write(buildMCPacket(0x00, []byte{0x05, 'e', 'n', '_', 'u', 's'}))
		_, _ = cClient.Write(buildMCServerKnownPacksPacket(nil))

		pid, pay, _, err := ReadMCPacket(rd, 16384)
		_ = cClient.Close()
		<-done
		if err != nil || pid != mcCfgDisconnectPacketID {
			t.Fatalf("expected Config Disconnect (0x02), got pid=0x%x err=%v", pid, err)
		}
		if !bytes.Contains(pay, []byte("https://203.0.113.200:8443/v/")) {
			t.Fatalf("expected verify URL in config disconnect NBT")
		}
	})

	t.Run("limbo_cap_falls_back_to_disconnect", func(t *testing.T) {
		proxy, _ := newTestLimboEnv(t, nil, nil)
		proxy.maxLimboSessions = 0
		cClient, cServer := net.Pipe()
		wrapped := &addrConn{
			Conn:   cServer,
			local:  mustTCPAddr("203.0.113.200", 25565),
			remote: mustTCPAddr("198.51.100.12", 55000),
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			proxy.HandleConn(ctx, wrapped)
		}()
		_, _ = cClient.Write(buildMCHandshakePacket(770, "mc.example.com", 25565, 2))
		_, _ = cClient.Write(buildMCLoginStartPacket("CappedUser"))

		_ = cClient.SetReadDeadline(time.Now().Add(2 * time.Second))
		pid, pay, _, err := ReadMCPacket(bufio.NewReader(cClient), 16384)
		_ = cClient.Close()
		<-done
		if err != nil || pid != 0x00 {
			t.Fatalf("expected Login Disconnect (0x00) when capped, got pid=0x%x err=%v", pid, err)
		}
		msg, _, err := ReadMCString(pay)
		if err != nil || !strings.Contains(msg, "https://203.0.113.200:8443/v/") {
			t.Fatalf("expected verify URL when capped, got %q err=%v", msg, err)
		}
	})
}

func TestMinecraftLimboPollingClearanceWithoutCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// No SetOnCleared callback wired -> verifies 500ms polling catches external/Redis clearances.
	proxy, st := newTestLimboEnv(t, nil, nil)
	spec, _ := lookupLimboProto(770)
	clientIP := "198.51.100.55"

	cClient, cServer := net.Pipe()
	wrapped := &addrConn{
		Conn:   cServer,
		local:  mustTCPAddr("203.0.113.200", 25565),
		remote: mustTCPAddr(clientIP, 55002),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		proxy.HandleConn(ctx, wrapped)
	}()

	_, _ = cClient.Write(buildMCHandshakePacket(770, "mc.example.com", 25565, 2))
	_, _ = cClient.Write(buildMCLoginStartWithUUID("PollUser", offlineUUID("PollUser")))

	rd := bufio.NewReader(cClient)
	_ = cClient.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, _, _ = ReadMCPacket(rd, 65536) // Login Success
	_, _ = cClient.Write(buildMCPacket(mcLoginAckPacketID, nil))
	_, _, _, _ = ReadMCPacket(rd, 65536) // Update Enabled Features
	_, _, _, _ = ReadMCPacket(rd, 65536) // Known Packs
	_, _ = cClient.Write(buildMCServerKnownPacksPacket(spec.knownPackVersions))
	for {
		pid, _, _, err := ReadMCPacket(rd, 131072)
		if err != nil {
			t.Fatal(err)
		}
		if pid == mcCfgFinishCPacketID {
			break
		}
	}
	_, _ = cClient.Write(buildMCPacket(mcCfgFinishSPacketID, nil))

	// Drain initial Play burst (18 packets: Login, Abilities, GameEvent, CenterChunk, ChunkBatchStart, 9 Chunks, ChunkBatchFinished, SyncPos, VerifyChat, ActionBar)
	for i := 0; i < 18; i++ {
		if _, _, _, err := ReadMCPacket(rd, 65536); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate another replica persisting clearance directly in the store.
	if err := st.SaveClearance(ctx, "minecraft", clientIP, 3600); err != nil {
		t.Fatal(err)
	}

	var sawCompleteChat, sawTransfer bool
	for i := 0; i < 5; i++ {
		pid, pay, _, err := ReadMCPacket(rd, 65536)
		if err != nil {
			t.Fatal(err)
		}
		if pid == spec.playSystemChat && bytes.Contains(pay, []byte("Redirecting you to the server")) {
			sawCompleteChat = true
		}
		if pid == spec.playTransfer {
			sawTransfer = true
			break
		}
	}
	if !sawCompleteChat || !sawTransfer {
		t.Fatalf("expected polled completion chat (%v) and Transfer packet (%v)", sawCompleteChat, sawTransfer)
	}
	_ = cClient.Close()
	<-done
}

func buildMCLoginStartForProto(protoVer int32, username string, uuid [16]byte) []byte {
	var payload []byte
	payload = AppendVarInt(payload, 0x00)
	payload = appendMCString(payload, username)
	switch {
	case protoVer >= 764:
		payload = append(payload, uuid[:]...)
	case protoVer >= 761 && protoVer <= 763:
		payload = append(payload, 0x01) // hasUUID = true
		payload = append(payload, uuid[:]...)
	case protoVer == 760:
		payload = append(payload, 0x01) // hasSigData = true
		payload = appendU64(payload, 123456789)
		payload = AppendVarInt(payload, 3)
		payload = append(payload, 0xAA, 0xBB, 0xCC)
		payload = AppendVarInt(payload, 2)
		payload = append(payload, 0xDD, 0xEE)
		payload = append(payload, 0x01) // hasUUID = true
		payload = append(payload, uuid[:]...)
	}
	var frame []byte
	frame = AppendVarInt(frame, int32(len(payload)))
	frame = append(frame, payload...)
	return frame
}

func assertChatPayloadAndExtractURL(t *testing.T, pay []byte, spec mcLimboProto, wantOverlay bool, wantSubstring string) string {
	t.Helper()
	switch spec.chatFmt {
	case chatLegacyNoSender:
		msg, rest, err := ReadMCString(pay)
		if err != nil || len(rest) != 1 {
			t.Fatalf("chatLegacyNoSender decode err=%v tail=%d", err, len(rest))
		}
		wantPos := byte(0)
		if wantOverlay {
			wantPos = 2
		}
		if rest[0] != wantPos {
			t.Fatalf("chatLegacyNoSender pos=%d, want %d", rest[0], wantPos)
		}
		if wantSubstring != "" && !strings.Contains(msg, wantSubstring) {
			t.Fatalf("chat missing %q: %s", wantSubstring, msg)
		}
		return msg
	case chatLegacyWithSender:
		msg, rest, err := ReadMCString(pay)
		if err != nil || len(rest) != 17 {
			t.Fatalf("chatLegacyWithSender decode err=%v tail=%d", err, len(rest))
		}
		wantPos := byte(0)
		if wantOverlay {
			wantPos = 2
		}
		if rest[0] != wantPos {
			t.Fatalf("chatLegacyWithSender pos=%d, want %d", rest[0], wantPos)
		}
		if wantSubstring != "" && !strings.Contains(msg, wantSubstring) {
			t.Fatalf("chat missing %q: %s", wantSubstring, msg)
		}
		return msg
	case chatSystem119VarInt:
		msg, rest, err := ReadMCString(pay)
		if err != nil {
			t.Fatalf("chatSystem119VarInt decode err=%v", err)
		}
		tp, tail, err := readVarIntBytes(rest)
		wantType := int32(1)
		if wantOverlay {
			wantType = 2
		}
		if err != nil || tp != wantType || len(tail) != 0 {
			t.Fatalf("chatSystem119VarInt type=%d want=%d tail=%d err=%v", tp, wantType, len(tail), err)
		}
		if wantSubstring != "" && !strings.Contains(msg, wantSubstring) {
			t.Fatalf("chat missing %q: %s", wantSubstring, msg)
		}
		return msg
	case chatSystemJSONBool:
		msg, rest, err := ReadMCString(pay)
		wantB := byte(0)
		if wantOverlay {
			wantB = 1
		}
		if err != nil || len(rest) != 1 || rest[0] != wantB {
			t.Fatalf("chatSystemJSONBool overlay=%x want=%d err=%v", rest, wantB, err)
		}
		if wantSubstring != "" && !strings.Contains(msg, wantSubstring) {
			t.Fatalf("chat missing %q: %s", wantSubstring, msg)
		}
		return msg
	default: // chatSystemNBTBool
		wantB := byte(0)
		if wantOverlay {
			wantB = 1
		}
		if len(pay) < 4 || pay[len(pay)-1] != wantB {
			t.Fatalf("chatSystemNBTBool overlay mismatch")
		}
		s := string(pay)
		if wantSubstring != "" && !strings.Contains(s, wantSubstring) {
			t.Fatalf("chat missing %q", wantSubstring)
		}
		return s
	}
}

func TestMinecraftLimboLegacyVersionsEndToEnd(t *testing.T) {
	versions := []struct {
		name  string
		proto int32
	}{
		{"1.13", 393},
		{"1.13.2", 404},
		{"1.14.4", 498},
		{"1.15.2", 578},
		{"1.16.1", 736},
		{"1.16.5", 754},
		{"1.17.1", 756},
		{"1.18.2", 758},
		{"1.19", 759},
		{"1.19.2", 760},
		{"1.19.3", 761},
		{"1.19.4", 762},
		{"1.20.1", 763},
		{"1.20.2", 764},
		{"1.20.4", 765},
	}

	for _, tc := range versions {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			st := store.NewMemoryStore()
			challenges := waf.NewChallengeService(st, 1, 300)
			portal := NewVerifyPortal(st, challenges, nil, nil)
			proxy, _ := newTestLimboEnv(t, nil, nil)
			proxy.gateStore = st
			proxy.rateCounter = st
			proxy.UpdateConfig(proxy.cfg, proxy.verifyCfg, nil, "verify")
			portal.SetOnCleared(func(service, clientIP string) {
				if service == "minecraft" {
					proxy.NotifyCleared(clientIP)
				}
			})

			spec, ok := lookupLimboProto(tc.proto)
			if !ok {
				t.Fatalf("missing proto %d", tc.proto)
			}

			clientIP := "198.51.100.88"
			wantUUID := offlineUUID("LegacyHero")
			cClient, cServer := net.Pipe()
			wrapped := &addrConn{
				Conn:   cServer,
				local:  mustTCPAddr("203.0.113.200", 25565),
				remote: mustTCPAddr(clientIP, 55200),
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				proxy.HandleConn(ctx, wrapped)
			}()

			_, _ = cClient.Write(buildMCHandshakePacket(tc.proto, "mc.example.com", 25565, 2))
			_, _ = cClient.Write(buildMCLoginStartForProto(tc.proto, "LegacyHero", wantUUID))

			rd := bufio.NewReader(cClient)
			_ = cClient.SetReadDeadline(time.Now().Add(3 * time.Second))

			// 1. Login Success
			pid, pay, _, err := ReadMCPacket(rd, 65536)
			if err != nil || pid != mcLoginSuccessPacketID {
				t.Fatalf("expected Login Success (0x02), got pid=0x%x err=%v", pid, err)
			}
			switch spec.loginSuccessFmt {
			case loginSuccessUUIDString:
				uuidStr, rest, err := ReadMCString(pay)
				if err != nil || uuidStr != formatUUIDHyphenated(wantUUID) {
					t.Fatalf("proto %d UUID string=%q want=%q err=%v", tc.proto, uuidStr, formatUUIDHyphenated(wantUUID), err)
				}
				uname, rest, err := ReadMCString(rest)
				if err != nil || uname != "LegacyHero" || len(rest) != 0 {
					t.Fatalf("proto %d LoginSuccess trailing=%x uname=%q err=%v", tc.proto, rest, uname, err)
				}
			case loginSuccessUUIDNoProps:
				if len(pay) < 16 || !bytes.Equal(pay[:16], wantUUID[:]) {
					t.Fatalf("proto %d LoginSuccess UUID mismatch", tc.proto)
				}
				uname, rest, err := ReadMCString(pay[16:])
				if err != nil || uname != "LegacyHero" || len(rest) != 0 {
					t.Fatalf("proto %d LoginSuccess trailing=%x uname=%q err=%v", tc.proto, rest, uname, err)
				}
			default:
				if len(pay) < 16 || !bytes.Equal(pay[:16], wantUUID[:]) {
					t.Fatalf("proto %d LoginSuccess UUID mismatch", tc.proto)
				}
				uname, rest, err := ReadMCString(pay[16:])
				if err != nil || uname != "LegacyHero" {
					t.Fatalf("proto %d LoginSuccess uname=%q err=%v", tc.proto, uname, err)
				}
				propCount, rest, err := readVarIntBytes(rest)
				if err != nil || propCount != 0 || len(rest) != 0 {
					t.Fatalf("proto %d expected 0 props and no trailing bytes, propCount=%d rest=%x err=%v", tc.proto, propCount, rest, err)
				}
			}

			// 2. Configuration phase on 1.20.2–1.20.4 (no Known Packs)
			if spec.hasConfigState {
				_, _ = cClient.Write(buildMCPacket(mcLoginAckPacketID, nil))
				pid, pay, _, err = ReadMCPacket(rd, 65536)
				if err != nil || pid != spec.cfgRegistry {
					t.Fatalf("proto %d expected cfgRegistry (0x%x), got 0x%x err=%v", tc.proto, spec.cfgRegistry, pid, err)
				}
				if len(pay) < 10 || pay[0] != nbtTagCompound || !bytes.Contains(pay, []byte("minecraft:plains")) {
					t.Fatalf("proto %d expected anonymous NBT registry codec, len=%d", tc.proto, len(pay))
				}
				pid, pay, _, err = ReadMCPacket(rd, 65536)
				if err != nil || pid != spec.cfgFinishC || len(pay) != 0 {
					t.Fatalf("proto %d expected cfgFinishC (0x%x), got 0x%x err=%v", tc.proto, spec.cfgFinishC, pid, err)
				}
				_, _ = cClient.Write(buildMCPacket(spec.cfgFinishS, nil))
			}

			// 3. Play burst
			pid, _, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playLogin {
				t.Fatalf("proto %d expected Play Login (0x%x), got 0x%x err=%v", tc.proto, spec.playLogin, pid, err)
			}
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playAbilities || len(pay) != 9 {
				t.Fatalf("proto %d expected Abilities (0x%x), got 0x%x len=%d err=%v", tc.proto, spec.playAbilities, pid, len(pay), err)
			}
			wantAbilities := byte(0x05)
			if !spec.sendChunks {
				wantAbilities = 0x07
			}
			if pay[0] != wantAbilities {
				t.Fatalf("proto %d abilities flags=0x%02x want 0x%02x", tc.proto, pay[0], wantAbilities)
			}

			if spec.sendGameEvent13 {
				pid, pay, _, err = ReadMCPacket(rd, 65536)
				if err != nil || pid != spec.playGameEvent || len(pay) != 5 || pay[0] != 13 {
					t.Fatalf("proto %d expected Game Event 13 (0x%x), got 0x%x err=%v", tc.proto, spec.playGameEvent, pid, err)
				}
			}
			if spec.sendChunks {
				pid, _, _, err = ReadMCPacket(rd, 65536)
				if err != nil || pid != spec.playCenterChunk {
					t.Fatalf("proto %d expected Set Center Chunk (0x%x), got 0x%x err=%v", tc.proto, spec.playCenterChunk, pid, err)
				}
				if spec.hasChunkBatch {
					pid, pay, _, err = ReadMCPacket(rd, 65536)
					if err != nil || pid != spec.playChunkBatchStart || len(pay) != 0 {
						t.Fatalf("proto %d expected Chunk Batch Start (0x%x), got 0x%x err=%v", tc.proto, spec.playChunkBatchStart, pid, err)
					}
				}
				seenCenter := false
				for i := 0; i < 9; i++ {
					pid, pay, _, err = ReadMCPacket(rd, 65536)
					if err != nil || pid != spec.playChunk {
						t.Fatalf("proto %d expected Chunk #%d (0x%x), got 0x%x err=%v", tc.proto, i, spec.playChunk, pid, err)
					}
					cx, cz := assertChunkPacketValid(t, pay, spec)
					if cx == 0 && cz == 0 {
						seenCenter = true
					}
				}
				if !seenCenter {
					t.Fatalf("proto %d missing center chunk (0,0)", tc.proto)
				}
				if spec.hasChunkBatch {
					pid, pay, _, err = ReadMCPacket(rd, 65536)
					if err != nil || pid != spec.playChunkBatchFinished {
						t.Fatalf("proto %d expected Chunk Batch Finished (0x%x), got 0x%x err=%v", tc.proto, spec.playChunkBatchFinished, pid, err)
					}
					bc, _, err := readVarIntBytes(pay)
					if err != nil || bc != 9 {
						t.Fatalf("proto %d expected batch size 9, got %d err=%v", tc.proto, bc, err)
					}
				}
			}

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playPosC {
				t.Fatalf("proto %d expected Sync Pos (0x%x), got 0x%x err=%v", tc.proto, spec.playPosC, pid, err)
			}
			x, y, z, tpID, err := readSyncPositionCoords(pay, spec)
			if err != nil || x != limboSpawnX || y != limboSpawnY || z != limboSpawnZ || tpID != 1 {
				t.Fatalf("proto %d spawn pos (%v,%v,%v) tp=%d err=%v", tc.proto, x, y, z, tpID, err)
			}

			// Verify chat link & action bar
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat {
				t.Fatalf("proto %d expected Verify Chat (0x%x), got 0x%x err=%v", tc.proto, spec.playSystemChat, pid, err)
			}
			chatStr := assertChatPayloadAndExtractURL(t, pay, spec, false, "open_url")
			linkMatch := regexp.MustCompile(`https://203\.0\.113\.200:8443/v/[A-Za-z0-9]+`).FindString(chatStr)
			if linkMatch == "" {
				t.Fatalf("proto %d missing verify URL in chat: %s", tc.proto, chatStr)
			}

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat {
				t.Fatalf("proto %d expected ActionBar Chat (0x%x), got 0x%x err=%v", tc.proto, spec.playSystemChat, pid, err)
			}
			assertChatPayloadAndExtractURL(t, pay, spec, true, limboActionBarText)

			// 4. Void fall rescue
			_, _ = cClient.Write(buildMCPlayerPosPacket(spec.playPosS, 8.5, 30.0, 8.5, tc.proto))
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playPosC {
				t.Fatalf("proto %d expected void-rescue Sync Pos (0x%x), got 0x%x err=%v", tc.proto, spec.playPosC, pid, err)
			}
			_, y, _, tpID, err = readSyncPositionCoords(pay, spec)
			if err != nil || y != limboSpawnY || tpID != 2 {
				t.Fatalf("proto %d void rescue y=%v tp=%d err=%v", tc.proto, y, tpID, err)
			}

			// 5. Chat re-prompt
			_, _ = cClient.Write(buildMCPacket(spec.playChatS, appendMCString(nil, "help")))
			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat {
				t.Fatalf("proto %d expected re-sent verify chat (0x%x), got 0x%x err=%v", tc.proto, spec.playSystemChat, pid, err)
			}
			assertChatPayloadAndExtractURL(t, pay, spec, false, linkMatch)

			// 6. Solve verification link -> completion chat + Play Disconnect (reconnect prompt)
			solvePortalVerifyLink(t, portal, linkMatch, clientIP)

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playSystemChat {
				t.Fatalf("proto %d expected completion chat (0x%x), got 0x%x err=%v", tc.proto, spec.playSystemChat, pid, err)
			}
			assertChatPayloadAndExtractURL(t, pay, spec, false, "Reconnect to enter")

			pid, pay, _, err = ReadMCPacket(rd, 65536)
			if err != nil || pid != spec.playDisconnect {
				t.Fatalf("proto %d expected Play Disconnect (0x%x), got 0x%x err=%v", tc.proto, spec.playDisconnect, pid, err)
			}
			if spec.disconnectUsesNBT {
				if !bytes.Contains(pay, []byte("Verification complete!")) {
					t.Fatalf("proto %d missing completion text in NBT disconnect", tc.proto)
				}
			} else {
				dMsg, dRest, dErr := ReadMCString(pay)
				if dErr != nil || len(dRest) != 0 || !strings.Contains(dMsg, "Verification complete!") {
					t.Fatalf("proto %d invalid JSON disconnect %q rest=%d err=%v", tc.proto, dMsg, len(dRest), dErr)
				}
			}
			_ = cClient.Close()
			<-done

			// 7. Reconnect with nextState=2 -> proxy lets client through to upstream immediately!
			cClient2, cServer2 := net.Pipe()
			wrapped2 := &addrConn{
				Conn:   cServer2,
				local:  mustTCPAddr("203.0.113.200", 25565),
				remote: mustTCPAddr(clientIP, 55201),
			}
			done2 := make(chan struct{})
			go func() {
				defer close(done2)
				proxy.HandleConn(ctx, wrapped2)
			}()
			_, _ = cClient2.Write(buildMCHandshakePacket(tc.proto, "mc.example.com", 25565, 2))
			_, _ = cClient2.Write(buildMCLoginStartForProto(tc.proto, "LegacyHero", wantUUID))
			_ = cClient2.SetReadDeadline(time.Now().Add(2 * time.Second))
			upOut, _ := io.ReadAll(cClient2)
			_ = cClient2.Close()
			<-done2

			if string(upOut) != "UPSTREAM_OK:ns=2:user=LegacyHero" {
				t.Fatalf("proto %d expected upstream pass-through, got %q", tc.proto, string(upOut))
			}
		})
	}
}

func TestParseMCLoginStartUUIDAndLegacyDisconnectJSON(t *testing.T) {
	customUUID := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

	// 1.19.2 (760): hasSigData + sig + hasUUID=true + UUID
	var p760 []byte
	p760 = append(p760, 0x01)
	p760 = appendU64(p760, 99)
	p760 = AppendVarInt(p760, 2)
	p760 = append(p760, 0x0A, 0x0B)
	p760 = AppendVarInt(p760, 1)
	p760 = append(p760, 0x0C)
	p760 = append(p760, 0x01)
	p760 = append(p760, customUUID[:]...)
	if got := parseMCLoginStartUUID(760, "Steve", p760); got != customUUID {
		t.Fatalf("760 UUID parse mismatch: got %x want %x", got, customUUID)
	}

	// 1.20.1 (763): hasUUID=true + UUID
	p763 := append([]byte{0x01}, customUUID[:]...)
	if got := parseMCLoginStartUUID(763, "Steve", p763); got != customUUID {
		t.Fatalf("763 UUID parse mismatch: got %x want %x", got, customUUID)
	}

	// 1.20.1 (763): hasUUID=false -> offlineUUID fallback
	if got := parseMCLoginStartUUID(763, "Steve", []byte{0x00}); got != offlineUUID("Steve") {
		t.Fatalf("763 hasUUID=false expected offlineUUID")
	}

	// Verify legacy Login Disconnect JSON events compatibility
	if j := BuildVerifyDisconnectJSONForProtocol("https://v.test/a", "Steve", 498); !strings.Contains(j, `"open_url"`) || strings.Contains(j, `"contents"`) {
		t.Fatalf("1.14.4 disconnect JSON should use open_url + value: %s", j)
	}
	if j := BuildVerifyDisconnectJSONForProtocol("https://v.test/a", "Steve", 578); !strings.Contains(j, `"copy_to_clipboard"`) || strings.Contains(j, `"contents"`) {
		t.Fatalf("1.15.2 disconnect JSON should use copy_to_clipboard + value: %s", j)
	}
	if j := BuildVerifyDisconnectJSONForProtocol("https://v.test/a", "Steve", 765); !strings.Contains(j, `"contents"`) {
		t.Fatalf("1.20.4 disconnect JSON should use contents: %s", j)
	}
	if j := BuildVerifyDisconnectJSONForProtocol("https://v.test/a", "Steve", 770); !strings.Contains(j, `"click_event"`) {
		t.Fatalf("1.21.5+ disconnect JSON should use click_event: %s", j)
	}
}

package tcpguard

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
)

const (
	nbtTagInt    byte = 0x03
	nbtTagFloat  byte = 0x05
	nbtTagDouble byte = 0x06
)

func nbtStartNamedRootCompound(dst []byte) []byte {
	// Named NBT (<= 1.20.1) starts with TAG_Compound + 2-byte empty root name length (0).
	return append(dst, nbtTagCompound, 0x00, 0x00)
}

func nbtFieldInt(dst []byte, name string, v int32) []byte {
	dst = append(dst, nbtTagInt)
	dst = nbtWriteName(dst, name)
	return appendU32(dst, uint32(v))
}

func nbtFieldFloat(dst []byte, name string, v float32) []byte {
	dst = append(dst, nbtTagFloat)
	dst = nbtWriteName(dst, name)
	return appendF32(dst, v)
}

func nbtFieldDouble(dst []byte, name string, v float64) []byte {
	dst = append(dst, nbtTagDouble)
	dst = nbtWriteName(dst, name)
	return appendF64(dst, v)
}

func nbtFieldStringList(dst []byte, name string, vals []string) []byte {
	dst = append(dst, nbtTagList)
	dst = nbtWriteName(dst, name)
	dst = append(dst, nbtTagString)
	dst = appendU32(dst, uint32(len(vals)))
	for _, s := range vals {
		dst = nbtWriteStringPayload(dst, s)
	}
	return dst
}

func nbtStartCompoundListField(dst []byte, name string, count int) []byte {
	dst = append(dst, nbtTagList)
	dst = nbtWriteName(dst, name)
	dst = append(dst, nbtTagCompound)
	return appendU32(dst, uint32(count))
}

func encodeNBTEmptyHeightmapsNamed() []byte {
	var b []byte
	b = nbtStartNamedRootCompound(b)
	b = append(b, nbtTagLongArray)
	b = nbtWriteName(b, "MOTION_BLOCKING")
	b = appendU32(b, 37)
	for i := 0; i < 37; i++ {
		b = appendU64(b, 0)
	}
	b = nbtEndCompound(b)
	return b
}

func formatUUIDHyphenated(u [16]byte) string {
	var hx [32]byte
	hex.Encode(hx[:], u[:])
	return string(hx[0:8]) + "-" + string(hx[8:12]) + "-" + string(hx[12:16]) + "-" + string(hx[16:20]) + "-" + string(hx[20:32])
}

func encodeJSONSimpleText(text, color string, bold bool) string {
	comp := map[string]any{"text": text}
	if color != "" {
		comp["color"] = color
	}
	if bold {
		comp["bold"] = true
	}
	b, _ := json.Marshal(comp)
	return string(b)
}

func encodeJSONVerifyChat(verifyURL, username string, protoVer int32, hasTransfer bool) string {
	greeting := "Verification required before joining.\n"
	if strings.TrimSpace(username) != "" {
		greeting = "Verification required for " + username + " before joining.\n"
	}
	footer := "\nOnce verified, you will be prompted to reconnect and enter the server."
	if hasTransfer {
		footer = "\nYou will be redirected to the server automatically once verified."
	}

	linkComp := map[string]any{
		"text":       verifyURL,
		"color":      "aqua",
		"underlined": true,
		"clickEvent": map[string]any{
			"action": "open_url",
			"value":  verifyURL,
		},
	}
	if protoVer > 0 && protoVer <= 578 {
		linkComp["hoverEvent"] = map[string]any{
			"action": "show_text",
			"value":  map[string]any{"text": "Click to open verification page"},
		}
	} else {
		linkComp["hoverEvent"] = map[string]any{
			"action":   "show_text",
			"contents": map[string]any{"text": "Click to open verification page"},
		}
	}

	comp := map[string]any{
		"text": "",
		"extra": []map[string]any{
			{"text": "[Gymbag] ", "color": "gold", "bold": true},
			{"text": greeting, "color": "white"},
			{"text": "Click to verify in your browser:\n", "color": "gray"},
			linkComp,
			{"text": footer, "color": "gray"},
		},
	}
	b, _ := json.Marshal(comp)
	return string(b)
}

func encodeJSONVerifyCompleteChat(hasTransfer bool) string {
	msg := "Verification complete! Reconnect to enter the server."
	if hasTransfer {
		msg = "Verification complete! Redirecting you to the server..."
	}
	comp := map[string]any{
		"text": "",
		"extra": []map[string]any{
			{"text": "[Gymbag] ", "color": "gold", "bold": true},
			{"text": msg, "color": "green"},
		},
	}
	b, _ := json.Marshal(comp)
	return string(b)
}

func appendOverworldDimElement(dst []byte, protoVer int32) []byte {
	dst = nbtFieldByte(dst, "piglin_safe", 0)
	dst = nbtFieldByte(dst, "natural", 1)
	dst = nbtFieldFloat(dst, "ambient_light", float32(math.Float32frombits(0)))
	dst = nbtFieldByte(dst, "respawn_anchor_works", 0)
	dst = nbtFieldByte(dst, "has_skylight", 1)
	dst = nbtFieldByte(dst, "bed_works", 1)
	dst = nbtFieldByte(dst, "has_raids", 1)
	dst = nbtFieldByte(dst, "ultrawarm", 0)
	dst = nbtFieldByte(dst, "has_ceiling", 0)

	if protoVer >= 758 {
		dst = nbtFieldString(dst, "infiniburn", "#minecraft:infiniburn_overworld")
	} else {
		dst = nbtFieldString(dst, "infiniburn", "minecraft:infiniburn_overworld")
	}

	if protoVer <= 736 {
		dst = nbtFieldString(dst, "name", "minecraft:overworld")
		dst = nbtFieldByte(dst, "shrunk", 0)
		dst = nbtFieldInt(dst, "logical_height", 256)
		return dst
	}

	dst = nbtFieldString(dst, "effects", "minecraft:overworld")
	dst = nbtFieldDouble(dst, "coordinate_scale", 1.0)
	if protoVer <= 754 {
		dst = nbtFieldInt(dst, "logical_height", 256)
	} else if protoVer <= 756 {
		dst = nbtFieldInt(dst, "min_y", 0)
		dst = nbtFieldInt(dst, "height", 256)
		dst = nbtFieldInt(dst, "logical_height", 256)
	} else {
		dst = nbtFieldInt(dst, "min_y", -64)
		dst = nbtFieldInt(dst, "height", 384)
		dst = nbtFieldInt(dst, "logical_height", 384)
	}

	if protoVer >= 759 {
		dst = nbtFieldInt(dst, "monster_spawn_block_light_limit", 0)
		dst = nbtStartCompoundField(dst, "monster_spawn_light_level")
		dst = nbtFieldString(dst, "type", "minecraft:uniform")
		dst = nbtStartCompoundField(dst, "value")
		dst = nbtFieldInt(dst, "min_inclusive", 0)
		dst = nbtFieldInt(dst, "max_inclusive", 7)
		dst = nbtEndCompound(dst)
		dst = nbtEndCompound(dst)
	}
	return dst
}

func encodeInlineOverworldDimNBT(protoVer int32) []byte {
	var b []byte
	b = nbtStartNamedRootCompound(b)
	b = appendOverworldDimElement(b, protoVer)
	b = nbtEndCompound(b)
	return b
}

var damageTypes762 = []string{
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
	"minecraft:player_attack",
	"minecraft:player_explosion",
	"minecraft:sonic_boom",
	"minecraft:stalagmite",
	"minecraft:starve",
	"minecraft:sting",
	"minecraft:sweet_berry_bush",
	"minecraft:thorns",
	"minecraft:thrown",
	"minecraft:trident",
	"minecraft:unattributed_fireball",
	"minecraft:wither",
	"minecraft:wither_skull",
}

func encodeLegacyDimensionCodecNBT(protoVer int32, namedRoot bool) []byte {
	var b []byte
	if namedRoot {
		b = nbtStartNamedRootCompound(b)
	} else {
		b = nbtStartRootCompound(b)
	}

	if protoVer <= 736 {
		b = nbtStartCompoundListField(b, "dimension", 1)
		b = appendOverworldDimElement(b, protoVer)
		b = nbtEndCompound(b) // end list entry 0
		b = nbtEndCompound(b) // end root
		return b
	}

	// 1. minecraft:dimension_type
	b = nbtStartCompoundField(b, "minecraft:dimension_type")
	b = nbtFieldString(b, "type", "minecraft:dimension_type")
	b = nbtStartCompoundListField(b, "value", 1)
	b = nbtFieldString(b, "name", "minecraft:overworld")
	b = nbtFieldInt(b, "id", 0)
	b = nbtStartCompoundField(b, "element")
	b = appendOverworldDimElement(b, protoVer)
	b = nbtEndCompound(b) // end element
	b = nbtEndCompound(b) // end entry 0
	b = nbtEndCompound(b) // end minecraft:dimension_type

	// 2. minecraft:worldgen/biome (plains at id=0 to match single-valued biome palette)
	b = nbtStartCompoundField(b, "minecraft:worldgen/biome")
	b = nbtFieldString(b, "type", "minecraft:worldgen/biome")
	b = nbtStartCompoundListField(b, "value", 1)
	b = nbtFieldString(b, "name", "minecraft:plains")
	b = nbtFieldInt(b, "id", 0)
	b = nbtStartCompoundField(b, "element")
	if protoVer <= 756 {
		b = nbtFieldString(b, "category", "plains")
		b = nbtFieldFloat(b, "depth", 0.125)
		b = nbtFieldFloat(b, "scale", 0.05)
		b = nbtFieldString(b, "precipitation", "rain")
	} else if protoVer <= 758 {
		b = nbtFieldString(b, "category", "plains")
		b = nbtFieldString(b, "precipitation", "rain")
	} else if protoVer <= 761 {
		b = nbtFieldString(b, "precipitation", "rain")
	} else {
		b = nbtFieldByte(b, "has_precipitation", 1)
	}
	b = nbtFieldFloat(b, "temperature", 0.8)
	b = nbtFieldFloat(b, "downfall", 0.4)
	b = nbtStartCompoundField(b, "effects")
	b = nbtFieldInt(b, "sky_color", 7907327)
	b = nbtFieldInt(b, "water_fog_color", 329011)
	b = nbtFieldInt(b, "fog_color", 12638463)
	b = nbtFieldInt(b, "water_color", 4159204)
	b = nbtStartCompoundField(b, "mood_sound")
	b = nbtFieldInt(b, "tick_delay", 6000)
	b = nbtFieldDouble(b, "offset", 2.0)
	b = nbtFieldString(b, "sound", "minecraft:ambient.cave")
	b = nbtFieldInt(b, "block_search_extent", 8)
	b = nbtEndCompound(b) // end mood_sound
	b = nbtEndCompound(b) // end effects
	b = nbtEndCompound(b) // end element
	b = nbtEndCompound(b) // end entry 0
	b = nbtEndCompound(b) // end minecraft:worldgen/biome

	// 3. minecraft:chat_type (1.19+)
	if protoVer == 759 {
		b = nbtStartCompoundField(b, "minecraft:chat_type")
		b = nbtFieldString(b, "type", "minecraft:chat_type")
		b = nbtStartCompoundListField(b, "value", 3)

		// id=0: minecraft:chat
		b = nbtFieldString(b, "name", "minecraft:chat")
		b = nbtFieldInt(b, "id", 0)
		b = nbtStartCompoundField(b, "element")
		b = nbtStartCompoundField(b, "chat")
		b = nbtStartCompoundField(b, "decoration")
		b = nbtFieldString(b, "translation_key", "chat.type.text")
		b = nbtStartCompoundField(b, "style")
		b = nbtEndCompound(b)
		b = nbtFieldStringList(b, "parameters", []string{"sender", "content"})
		b = nbtEndCompound(b) // end decoration
		b = nbtEndCompound(b) // end chat
		b = nbtStartCompoundField(b, "narration")
		b = nbtFieldString(b, "priority", "chat")
		b = nbtStartCompoundField(b, "decoration")
		b = nbtFieldString(b, "translation_key", "chat.type.text.narrate")
		b = nbtStartCompoundField(b, "style")
		b = nbtEndCompound(b)
		b = nbtFieldStringList(b, "parameters", []string{"sender", "content"})
		b = nbtEndCompound(b) // end decoration
		b = nbtEndCompound(b) // end narration
		b = nbtEndCompound(b) // end element
		b = nbtEndCompound(b) // end entry 0

		// id=1: minecraft:system
		b = nbtFieldString(b, "name", "minecraft:system")
		b = nbtFieldInt(b, "id", 1)
		b = nbtStartCompoundField(b, "element")
		b = nbtStartCompoundField(b, "chat")
		b = nbtEndCompound(b)
		b = nbtStartCompoundField(b, "narration")
		b = nbtFieldString(b, "priority", "system")
		b = nbtEndCompound(b)
		b = nbtEndCompound(b) // end element
		b = nbtEndCompound(b) // end entry 1

		// id=2: minecraft:game_info
		b = nbtFieldString(b, "name", "minecraft:game_info")
		b = nbtFieldInt(b, "id", 2)
		b = nbtStartCompoundField(b, "element")
		b = nbtStartCompoundField(b, "overlay")
		b = nbtEndCompound(b)
		b = nbtEndCompound(b) // end element
		b = nbtEndCompound(b) // end entry 2

		b = nbtEndCompound(b) // end minecraft:chat_type
	} else if protoVer >= 760 {
		b = nbtStartCompoundField(b, "minecraft:chat_type")
		b = nbtFieldString(b, "type", "minecraft:chat_type")
		b = nbtStartCompoundListField(b, "value", 1)
		b = nbtFieldString(b, "name", "minecraft:chat")
		b = nbtFieldInt(b, "id", 0)
		b = nbtStartCompoundField(b, "element")
		b = nbtStartCompoundField(b, "chat")
		b = nbtFieldString(b, "translation_key", "chat.type.text")
		b = nbtFieldStringList(b, "parameters", []string{"sender", "content"})
		b = nbtEndCompound(b) // end chat
		b = nbtStartCompoundField(b, "narration")
		b = nbtFieldString(b, "translation_key", "chat.type.text.narrate")
		b = nbtFieldStringList(b, "parameters", []string{"sender", "content"})
		b = nbtEndCompound(b) // end narration
		b = nbtEndCompound(b) // end element
		b = nbtEndCompound(b) // end entry 0
		b = nbtEndCompound(b) // end minecraft:chat_type
	}

	// 4. minecraft:damage_type & empty trim registries (1.19.4+)
	if protoVer >= 762 {
		dts := make([]string, 0, len(damageTypes762)+2)
		dts = append(dts, damageTypes762...)
		if protoVer >= 763 {
			dts = append(dts, "minecraft:generic_kill", "minecraft:outside_border")
		}
		b = nbtStartCompoundField(b, "minecraft:damage_type")
		b = nbtFieldString(b, "type", "minecraft:damage_type")
		b = nbtStartCompoundListField(b, "value", len(dts))
		for i, dt := range dts {
			msgID := strings.TrimPrefix(dt, "minecraft:")
			b = nbtFieldString(b, "name", dt)
			b = nbtFieldInt(b, "id", int32(i))
			b = nbtStartCompoundField(b, "element")
			b = nbtFieldString(b, "scaling", "when_caused_by_living_non_player")
			b = nbtFieldString(b, "message_id", msgID)
			b = nbtFieldFloat(b, "exhaustion", 0.1)
			b = nbtEndCompound(b) // end element
			b = nbtEndCompound(b) // end entry
		}
		b = nbtEndCompound(b) // end minecraft:damage_type

		for _, emptyReg := range []string{"minecraft:trim_pattern", "minecraft:trim_material"} {
			b = nbtStartCompoundField(b, emptyReg)
			b = nbtFieldString(b, "type", emptyReg)
			b = nbtStartCompoundListField(b, "value", 0)
			b = nbtEndCompound(b)
		}
	}

	b = nbtEndCompound(b) // end root
	return b
}

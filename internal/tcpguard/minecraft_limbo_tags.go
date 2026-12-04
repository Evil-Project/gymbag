package tcpguard

// Vanilla tag names synchronized during Configuration to prevent unbound tag errors on 26.1+ clients.

var limboBlockTags = []string{
	"acacia_logs", "air", "all_hanging_signs", "all_signs", "ancient_city_replaceable", "animals_spawnable_on",
	"anvil", "armadillo_spawnable_on", "axolotls_spawnable_on", "azalea_grows_on", "azalea_root_replaceable", "badlands_terracotta",
	"bamboo_blocks", "banners", "bars", "base_stone_nether", "base_stone_overworld", "bats_spawnable_on",
	"beacon_base_blocks", "beds", "bee_attractive", "bee_growables", "beehives", "beneath_bamboo_podzol_replaceable",
	"beneath_tree_podzol_replaceable", "birch_logs", "blocks_dolphin_jump", "blocks_fluid_flow", "blocks_lava_fire_spread", "blocks_motion",
	"blocks_motion_in_heightmap", "blocks_motion_in_heightmap_no_leaves", "blocks_motion_no_leaves", "blocks_wind_charge_explosions", "buttons", "camel_sand_step_sound_blocks",
	"camels_spawnable_on", "campfires", "can_glide_through", "candle_cakes", "candles", "cannot_place_basalt_pillar_on",
	"cannot_replace_below_tree_trunk", "cannot_support_kelp", "cannot_support_seagrass", "cannot_support_snow_layer", "cat_does_not_teleport_to", "cats_can_lie_on",
	"cats_can_sit_on", "cauldrons", "causes_continuous_geyser_eruptions", "causes_periodic_geyser_eruptions", "causes_suffocation", "cave_vines",
	"ceiling_hanging_signs", "chains", "cherry_logs", "climbable", "coal_ores", "combination_step_sound_blocks",
	"completes_find_tree_tutorial", "concrete", "concrete_powders", "concrete_slabs", "concrete_stairs", "conduit_effect_block",
	"convertable_to_mud", "convertible_to_mud", "copper", "copper_chests", "copper_golem_statues", "copper_ores",
	"coral_blocks", "coral_plants", "corals", "crimson_stems", "crops", "crystal_sound_blocks",
	"cushion_uses_collision_shape", "dampens_vibrations", "dangerous_for_teleportation", "dark_oak_logs", "deepslate_ore_replaceables", "default_immune_to",
	"diamond_ores", "dirt", "does_not_block_hoppers", "doors", "dragon_immune", "dragon_transparent",
	"dripstone_replaceable_blocks", "edible_for_sheep", "emerald_ores", "enables_bubble_column_drag_down", "enables_bubble_column_push_up", "enchantment_power_provider",
	"enchantment_power_transmitter", "enderman_does_not_teleport_to", "enderman_holdable", "entities_can_teleport_to", "fall_damage_resetting", "features_cannot_replace",
	"fence_gates", "fences", "fire", "flower_pots", "flowers", "forest_rock_can_place_on",
	"fox_immune_to", "foxes_spawnable_on", "frog_prefer_jump_to", "frogs_spawnable_on", "geode_invalid_blocks", "glazed_terracotta",
	"goats_spawnable_on", "gold_ores", "grass_blocks", "grows_crops", "guarded_by_piglins", "happy_ghast_avoids",
	"height_specific_ore_replaceables", "hoglin_repellents", "huge_brown_mushroom_can_place_on", "huge_red_mushroom_can_place_on", "ice", "ice_melts_when_destroyed_above",
	"ice_spike_replaceable", "impermeable", "incorrect_for_copper_tool", "incorrect_for_diamond_tool", "incorrect_for_gold_tool", "incorrect_for_iron_tool",
	"incorrect_for_netherite_tool", "incorrect_for_stone_tool", "incorrect_for_wooden_tool", "infiniburn_end", "infiniburn_nether", "infiniburn_overworld",
	"inside_step_sound_blocks", "invalid_spawn_inside", "iron_ores", "jungle_logs", "lanterns", "lapis_ores",
	"lava_pool_stone_cannot_replace", "leaves", "lightning_rods", "logs", "logs_that_burn", "lush_ground_replaceable",
	"maintains_farmland", "mangrove_logs", "mangrove_logs_can_grow_through", "mangrove_roots_can_grow_through", "mineable/axe", "mineable/hoe",
	"mineable/pickaxe", "mineable/shovel", "mob_interactable_doors", "mooshrooms_spawnable_on", "moss_blocks", "moss_replaceable",
	"mud", "needs_diamond_tool", "needs_iron_tool", "needs_stone_tool", "nether_carver_replaceables", "nether_portal_frame",
	"nylium", "oak_logs", "occludes_vibration_signals", "ores", "overrides_mushroom_light_requirement", "overworld_carver_replaceables",
	"overworld_natural_logs", "pale_oak_logs", "parrots_spawnable_on", "piglin_repellents", "planks", "polar_bear_immune_to",
	"polar_bears_spawnable_on_alternate", "poplar_logs", "portals", "pressure_plates", "prevent_mob_spawning_inside", "prevents_nearby_leaf_decay",
	"rabbits_spawnable_on", "rails", "redstone_ores", "replaceable", "replaceable_by_mushrooms", "replaceable_by_trees",
	"required_for_poplar_leaf_ambience", "sand", "saplings", "sculk_growth_inhibitors", "sculk_replaceable", "sculk_replaceable_world_gen",
	"shears_extreme_breaking_speed", "shears_major_breaking_speed", "shears_minor_breaking_speed", "shulker_boxes", "shulker_does_not_teleport_to", "signs",
	"skulls", "slabs", "small_flowers", "smelts_to_glass", "snaps_goat_horn", "sniffer_diggable_block",
	"sniffer_egg_hatch_boost", "snow", "snow_golem_immune_to", "soul_fire_base_blocks", "soul_speed_blocks", "speeds_up_zombie_villager_curing",
	"speleothems", "spruce_logs", "stairs", "standing_signs", "stone_bricks", "stone_buttons",
	"stone_ore_replaceables", "stone_pressure_plates", "stray_immune_to", "strider_warm_blocks", "substrate_overworld", "sulfur_spike_replaceable_blocks",
	"support_override_cactus_flower", "support_override_snow_layer", "supports_azalea", "supports_bamboo", "supports_big_dripleaf", "supports_cactus",
	"supports_chorus_flower", "supports_chorus_plant", "supports_cocoa", "supports_crimson_fungus", "supports_crimson_roots", "supports_crops",
	"supports_dry_vegetation", "supports_frogspawn", "supports_hanging_mangrove_propagule", "supports_lily_pad", "supports_mangrove_propagule", "supports_melon_stem",
	"supports_melon_stem_fruit", "supports_nether_sprouts", "supports_nether_wart", "supports_pumpkin_stem", "supports_pumpkin_stem_fruit", "supports_small_dripleaf",
	"supports_stem_crops", "supports_stem_fruit", "supports_sugar_cane", "supports_sugar_cane_adjacently", "supports_vegetation", "supports_warped_fungus",
	"supports_warped_roots", "supports_wither_rose", "suppresses_bounce", "sword_efficient", "sword_instantly_mines", "terracotta",
	"trail_ruins_replaceable", "trapdoors", "triggers_ambient_desert_dry_vegetation_block_sounds", "triggers_ambient_desert_sand_block_sounds", "triggers_ambient_dried_ghast_block_sounds", "turns_into_dirt_path",
	"turns_into_farmland", "uncarvable", "underwater_bonemeals", "unstable_bottom_center", "valid_spawn", "vibration_resonators",
	"villager_babies_can_jump_on_bed", "villagers_can_sleep_on_bed", "wall_corals", "wall_hanging_signs", "wall_post_override", "wall_signs",
	"walls", "warped_stems", "wart_blocks", "washed_away_by_fluids", "wither_immune", "wither_immune_to",
	"wither_skeleton_immune_to", "wither_summon_base_blocks", "wolves_spawnable_on", "wooden_buttons", "wooden_doors", "wooden_fences",
	"wooden_pressure_plates", "wooden_shelves", "wooden_slabs", "wooden_stairs", "wooden_trapdoors", "wool",
	"wool_carpets", "wool_slabs", "wool_stairs",
}

var limboItemTags = []string{
	"acacia_logs", "anvil", "armadillo_food", "arrows", "axes", "axolotl_food",
	"bamboo_blocks", "banners", "bars", "beacon_payment_items", "beds", "bee_food",
	"birch_logs", "boats", "book_cloning_target", "bookshelf_books", "breaks_decorated_pots", "brewing_fuel",
	"brewing_potion_inputs", "bundles", "buttons", "camel_food", "camel_husk_food", "candles",
	"cat_collar_dyes", "cat_food", "cauldron_can_remove_dye", "chains", "cherry_logs", "chest_armor",
	"chest_boats", "chicken_food", "clonable_maps", "cluster_max_harvestables", "coal_ores", "coals",
	"compasses", "completes_find_tree_tutorial", "concrete", "concrete_powders", "concrete_slabs", "concrete_stairs",
	"copper", "copper_chests", "copper_golem_statues", "copper_ores", "copper_tool_materials", "cow_food",
	"creeper_drop_music_discs", "creeper_igniters", "crimson_stems", "cushions", "dampens_vibrations", "dark_oak_logs",
	"decorated_pot_ingredients", "decorated_pot_sherds", "diamond_ores", "diamond_tool_materials", "dirt", "doors",
	"douses_campfires", "drowned_preferred_weapons", "duplicates_allays", "dyes", "eggs", "emerald_ores",
	"enchantable/armor", "enchantable/bow", "enchantable/chest_armor", "enchantable/crossbow", "enchantable/durability", "enchantable/equippable",
	"enchantable/fire_aspect", "enchantable/fishing", "enchantable/foot_armor", "enchantable/head_armor", "enchantable/leg_armor", "enchantable/lunge",
	"enchantable/mace", "enchantable/melee_weapon", "enchantable/mining", "enchantable/mining_loot", "enchantable/sharp_weapon", "enchantable/sweeping",
	"enchantable/trident", "enchantable/vanishing", "enchantable/weapon", "extendable_maps", "fence_gates", "fences",
	"fishes", "flowers", "foot_armor", "fox_food", "freeze_immune_wearables", "frog_food",
	"furnace_fuel_bottom_takeable", "furnace_minecart_fuel", "gaze_disguise_equipment", "glazed_terracotta", "goat_food", "gold_ores",
	"gold_tool_materials", "grass_blocks", "hanging_signs", "happy_ghast_food", "happy_ghast_tempt_items", "harnesses",
	"head_armor", "hoes", "hoglin_food", "horse_food", "horse_tempt_items", "ignored_by_piglin_babies",
	"iron_ores", "iron_tool_materials", "jungle_logs", "lanterns", "lapis_ores", "leaves",
	"lectern_books", "leg_armor", "lightning_rods", "llama_food", "llama_tempt_items", "logs",
	"logs_that_burn", "loom_dyes", "loom_patterns", "mangrove_logs", "map_invisibility_equipment", "meat",
	"metal_nuggets", "moss_blocks", "mud", "mushrooms", "nautilus_bucket_food", "nautilus_food",
	"nautilus_taming_items", "netherite_tool_materials", "non_flammable_wood", "noteblock_top_instruments", "oak_logs", "ocelot_food",
	"ores", "pale_oak_logs", "panda_eats_from_ground", "panda_food", "parrot_food", "parrot_poisonous_food",
	"pickaxes", "pig_food", "piglin_food", "piglin_loved", "piglin_preferred_weapons", "piglin_repellents",
	"piglin_safe_armor", "pillager_preferred_weapons", "planks", "poplar_logs", "rabbit_food", "rails",
	"redstone_ores", "repairs_chain_armor", "repairs_copper_armor", "repairs_diamond_armor", "repairs_gold_armor", "repairs_iron_armor",
	"repairs_leather_armor", "repairs_netherite_armor", "repairs_turtle_helmet", "repairs_wolf_armor", "sand", "saplings",
	"shearable_from_copper_golem", "sheep_food", "shovels", "shulker_boxes", "signs", "skeleton_preferred_weapons",
	"skulls", "slabs", "small_flowers", "smelts_to_glass", "sniffer_food", "soul_fire_base_blocks",
	"spears", "spruce_logs", "stairs", "stone_bricks", "stone_buttons", "stone_crafting_materials",
	"stone_tool_materials", "strider_food", "strider_tempt_items", "sulfur_cube_archetype/bouncy", "sulfur_cube_archetype/explosive", "sulfur_cube_archetype/fast_flat",
	"sulfur_cube_archetype/fast_sliding", "sulfur_cube_archetype/high_resistance", "sulfur_cube_archetype/hot", "sulfur_cube_archetype/light", "sulfur_cube_archetype/regular", "sulfur_cube_archetype/slow_bouncy",
	"sulfur_cube_archetype/slow_flat", "sulfur_cube_archetype/slow_sliding", "sulfur_cube_archetype/sticky", "sulfur_cube_food", "sulfur_cube_swallowable", "swords",
	"terracotta", "trapdoors", "trim_materials", "trimmable_armor", "turtle_food", "villager_picks_up",
	"villager_plantable_seeds", "walls", "warped_stems", "wart_blocks", "wither_skeleton_disliked_weapons", "wolf_collar_dyes",
	"wolf_food", "wooden_buttons", "wooden_doors", "wooden_fences", "wooden_pressure_plates", "wooden_shelves",
	"wooden_slabs", "wooden_stairs", "wooden_tool_materials", "wooden_trapdoors", "wool", "wool_carpets",
	"wool_slabs", "wool_stairs", "zombie_horse_food",
}

var limboEntityTypeTags = []string{
	"accepts_iron_golem_gift", "aquatic", "arrows", "arthropod", "axolotl_always_hostiles", "axolotl_hunt_targets",
	"beehive_inhabitors", "boat", "burn_in_daylight", "can_breathe_under_water", "can_equip_harness", "can_equip_saddle",
	"can_float_while_ridden", "can_turn_in_boats", "can_wear_horse_armor", "can_wear_nautilus_armor", "candidate_for_iron_golem_gift", "cannot_be_age_locked",
	"cannot_be_dismounted_by_item_usage", "cannot_be_pushed_onto_boats", "deflects_projectiles", "dismounts_underwater", "fall_damage_immune", "followable_friendly_mobs",
	"freeze_hurts_extra_types", "freeze_immune_entity_types", "frog_food", "ignores_poison_and_regen", "illager", "illager_friends",
	"immune_to_infested", "immune_to_oozing", "impact_projectiles", "inverted_healing_and_harm", "nautilus_hostiles", "no_anger_from_wind_charge",
	"non_controlling_rider", "not_affected_by_geysers", "not_scary_for_pufferfish", "powder_snow_walkable_mobs", "raiders", "redirectable_projectile",
	"sensitive_to_bane_of_arthropods", "sensitive_to_impaling", "sensitive_to_smite", "skeletons", "undead", "wither_friends",
	"zombies",
}

var limboFluidTags = []string{
	"axolotl_tries_to_find", "bubble_column_can_occupy", "dolphin_tries_to_find", "entity_floatable", "frog_tries_to_find_land_near", "lava",
	"supports_frogspawn", "supports_lily_pad", "supports_sugar_cane_adjacently", "water",
}

var limboGameEventTags = []string{
	"allay_can_listen", "ignore_vibrations_sneaking", "shrieker_can_listen", "vibrations", "warden_can_listen",
}

var limboPointOfInterestTags = []string{
	"acquirable_job_site", "bee_home", "village",
}

var limboDamageTypeTags = []string{
	"always_hurts_ender_dragons", "always_kills_armor_stands", "always_most_significant_fall", "always_triggers_silverfish", "avoids_guardian_thorns", "burn_from_stepping",
	"burns_armor_stands", "bypasses_armor", "bypasses_cooldown", "bypasses_effects", "bypasses_enchantments", "bypasses_invulnerability",
	"bypasses_resistance", "bypasses_shield", "bypasses_wolf_armor", "can_break_armor_stand", "damages_helmet", "ignites_armor_stands",
	"is_drowning", "is_explosion", "is_fall", "is_fire", "is_freezing", "is_lightning",
	"is_player_attack", "is_projectile", "mace_smash", "no_anger", "no_impact", "no_knockback",
	"no_wolf_retaliation", "panic_causes", "panic_environmental_causes", "sulfur_cube_with_block_immune_to", "witch_resistant_to", "wither_immune_to",
}

var limboBiomeTags = []string{
	"allows_surface_slime_spawns", "allows_tropical_fish_spawns_at_any_height", "has_structure/abandoned_camp_bamboo_jungle", "has_structure/abandoned_camp_birch_forest", "has_structure/abandoned_camp_cherry_grove", "has_structure/abandoned_camp_dappled_forest",
	"has_structure/abandoned_camp_flower_forest", "has_structure/abandoned_camp_forest", "has_structure/abandoned_camp_meadow", "has_structure/abandoned_camp_old_growth_birch_forest", "has_structure/abandoned_camp_old_growth_pine_taiga", "has_structure/abandoned_camp_old_growth_spruce_taiga",
	"has_structure/abandoned_camp_pale_garden", "has_structure/abandoned_camp_savanna", "has_structure/abandoned_camp_snowy_taiga", "has_structure/abandoned_camp_sparse_jungle", "has_structure/abandoned_camp_swamp", "has_structure/abandoned_camp_taiga",
	"has_structure/abandoned_camp_windswept_forest", "has_structure/abandoned_camp_wooded_badlands", "has_structure/ancient_city", "has_structure/bastion_remnant", "has_structure/buried_treasure", "has_structure/desert_pyramid",
	"has_structure/end_city", "has_structure/igloo", "has_structure/jungle_temple", "has_structure/mineshaft", "has_structure/mineshaft_mesa", "has_structure/nether_fortress",
	"has_structure/nether_fossil", "has_structure/ocean_monument", "has_structure/ocean_ruin_cold", "has_structure/ocean_ruin_warm", "has_structure/pillager_outpost", "has_structure/ruined_portal_desert",
	"has_structure/ruined_portal_jungle", "has_structure/ruined_portal_mountain", "has_structure/ruined_portal_nether", "has_structure/ruined_portal_ocean", "has_structure/ruined_portal_standard", "has_structure/ruined_portal_swamp",
	"has_structure/shipwreck", "has_structure/shipwreck_beached", "has_structure/stronghold", "has_structure/swamp_hut", "has_structure/trail_ruins", "has_structure/trial_chambers",
	"has_structure/village_desert", "has_structure/village_plains", "has_structure/village_savanna", "has_structure/village_snowy", "has_structure/village_taiga", "has_structure/woodland_mansion",
	"is_badlands", "is_beach", "is_deep_ocean", "is_end", "is_forest", "is_hill",
	"is_jungle", "is_mountain", "is_nether", "is_ocean", "is_overworld", "is_river",
	"is_savanna", "is_taiga", "mineshaft_blocking", "more_frequent_drowned_spawns", "polar_bears_spawn_on_alternate_blocks", "produces_corals_from_bonemeal",
	"reduce_water_ambient_spawns", "required_ocean_monument_surrounding", "spawns_cold_variant_farm_animals", "spawns_cold_variant_frogs", "spawns_coral_variant_zombie_nautilus", "spawns_gold_rabbits",
	"spawns_snow_foxes", "spawns_warm_variant_farm_animals", "spawns_warm_variant_frogs", "spawns_white_rabbits", "stronghold_biased_to", "water_on_map_outlines",
	"without_wandering_trader_spawns", "without_zombie_sieges",
}

var limboEnchantmentTags = []string{
	"curse", "double_trade_price", "exclusive_set/armor", "exclusive_set/boots", "exclusive_set/bow", "exclusive_set/crossbow",
	"exclusive_set/damage", "exclusive_set/mining", "exclusive_set/riptide", "in_enchanting_table", "non_treasure", "on_mob_spawn_equipment",
	"on_random_loot", "on_traded_equipment", "prevents_bee_spawns_when_mining", "prevents_decorated_pot_shattering", "prevents_ice_melting", "prevents_infested_spawns",
	"smelts_loot", "tooltip_order", "tradeable", "treasure",
}

var limboBannerPatternTags = []string{
	"no_item_required", "pattern_item/bordure_indented", "pattern_item/creeper", "pattern_item/field_masoned", "pattern_item/flow", "pattern_item/flower",
	"pattern_item/globe", "pattern_item/guster", "pattern_item/mojang", "pattern_item/piglin", "pattern_item/skull",
}

var limboPotionTags = []string{
	"douses_fire", "extinguishes_entities", "hurts_water_sensitive_entities", "rehydrates_axolotls", "tradeable",
}

type limboTagEntry struct {
	name string
	ids  []int32
}

type limboTagRegistry struct {
	id      string
	entries []limboTagEntry
}

func makeEmptyTagEntries(names []string) []limboTagEntry {
	out := make([]limboTagEntry, len(names))
	for i, n := range names {
		out[i] = limboTagEntry{name: n}
	}
	return out
}

func buildMCUpdateTagsPacket(protoVer int32, spec mcLimboProto) []byte {
	regs := []limboTagRegistry{
		{id: "minecraft:block", entries: makeEmptyTagEntries(limboBlockTags)},
		{id: "minecraft:item", entries: makeEmptyTagEntries(limboItemTags)},
		{id: "minecraft:entity_type", entries: makeEmptyTagEntries(limboEntityTypeTags)},
		{id: "minecraft:fluid", entries: makeEmptyTagEntries(limboFluidTags)},
		{id: "minecraft:game_event", entries: makeEmptyTagEntries(limboGameEventTags)},
		{id: "minecraft:point_of_interest_type", entries: makeEmptyTagEntries(limboPointOfInterestTags)},
		{id: "minecraft:damage_type", entries: makeEmptyTagEntries(limboDamageTypeTags)},
		{id: "minecraft:worldgen/biome", entries: makeEmptyTagEntries(limboBiomeTags)},
	}
	if protoVer >= 767 {
		regs = append(regs, limboTagRegistry{
			id: "minecraft:painting_variant",
			entries: []limboTagEntry{
				{name: "placeable", ids: []int32{0}},
			},
		})
	}
	if protoVer >= 771 {
		regs = append(regs, limboTagRegistry{
			id: "minecraft:dialog",
			entries: []limboTagEntry{
				{name: "pause_screen_additions"},
				{name: "quick_actions"},
			},
		})
	}
	if protoVer >= 774 {
		// Indices match alphabetical minecraft:timeline order: 0=day, 1=early_game, 2=moon, 3=villager_schedule.
		regs = append(regs, limboTagRegistry{
			id: "minecraft:timeline",
			entries: []limboTagEntry{
				{name: "universal", ids: []int32{3}},
				{name: "in_nether", ids: []int32{3}},
				{name: "in_end", ids: []int32{3}},
				{name: "in_overworld", ids: []int32{3, 0, 2, 1}},
			},
		})
	}
	if protoVer >= 775 {
		// Instrument indices match alphabetical order:
		// 0=admire, 1=call, 2=dream, 3=feel, 4=ponder, 5=seek, 6=sing, 7=yearn.
		regs = append(regs,
			limboTagRegistry{id: "minecraft:banner_pattern", entries: makeEmptyTagEntries(limboBannerPatternTags)},
			limboTagRegistry{id: "minecraft:enchantment", entries: makeEmptyTagEntries(limboEnchantmentTags)},
			limboTagRegistry{
				id: "minecraft:instrument",
				entries: []limboTagEntry{
					{name: "screaming_goat_horns", ids: []int32{0, 1, 7, 2}},
					{name: "goat_horns", ids: []int32{4, 6, 5, 3, 0, 1, 7, 2}},
					{name: "regular_goat_horns", ids: []int32{4, 6, 5, 3}},
				},
			},
			limboTagRegistry{id: "minecraft:potion", entries: makeEmptyTagEntries(limboPotionTags)},
		)
	}

	var p []byte
	p = AppendVarInt(p, int32(len(regs)))
	for _, r := range regs {
		p = appendMCString(p, r.id)
		p = AppendVarInt(p, int32(len(r.entries)))
		for _, e := range r.entries {
			p = appendMCString(p, "minecraft:"+e.name)
			p = AppendVarInt(p, int32(len(e.ids)))
			for _, id := range e.ids {
				p = AppendVarInt(p, id)
			}
		}
	}
	return buildMCPacket(spec.cfgUpdateTags, p)
}

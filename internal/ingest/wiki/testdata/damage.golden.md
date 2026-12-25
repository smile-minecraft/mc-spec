=== SECTION 0 ===
path: Damage
section: 
anchor: 
depth: 0
lines: 11
summary: Damage is the means by which health is reduced in Minecraft. Damage can be caused by mob attacks, falling, lava and many other sources.
source: minecraft.wiki (cleaned)
source_url: https://minecraft.wiki/w/Damage
license: CC BY-SA 3.0
tier: secondary
--- content ---
| Property | Value |
| --- | --- |
| Title | Damage |
| Health | 20 |
| Armor | 30 |
| Stackable | Yes |
| Hardness | 2 |

**Damage** is the means by which health is reduced in *Minecraft*. Damage can be caused by mob attacks, falling, lava and many other sources.

In Java Edition a player has 20 health points (10 hearts).
--- end ---

=== SECTION 1 ===
path: Damage > Damage types
section: Damage types
anchor: Damage_types
depth: 1
lines: 7
summary: Damage sources
source: minecraft.wiki (cleaned)
source_url: https://minecraft.wiki/w/Damage#Damage_types
license: CC BY-SA 3.0
tier: secondary
--- content ---
**Damage sources**

| Source | Damage | Bypasses armor |
| --- | --- | --- |
| Fall damage | 1 per block | No |
| Lava | 4 per half second | No |
| Void | 4 per tick | Yes |
--- end ---

=== SECTION 2 ===
path: Damage > Armor defense
section: Armor defense
anchor: Armor_defense
depth: 1
lines: 14
summary: Armor reduces incoming damage. The reduction is computed with the formula
source: minecraft.wiki (cleaned)
source_url: https://minecraft.wiki/w/Damage#Armor_defense
license: CC BY-SA 3.0
tier: secondary
--- content ---
Armor reduces incoming damage. The reduction is computed with the formula
$damage = damage \times \left(1 - \frac{\max(20 - armor, armor / 5)}{25}\right)$
where *armor* is the total armor points of the player.

The vanilla implementation is:

```java
public float getDamageAfterArmorAbsorb(DamageSource source, float damage) {
    if (!source.isBypassArmor()) {
        damage = CombatRules.getDamageAfterAbsorb(damage, armorValue, toughness);
    }
    return damage;
}
```
--- end ---

=== SECTION 3 ===
path: Damage > Armor defense > Toughness
section: Armor defense > Toughness
anchor: Toughness
depth: 2
lines: 1
summary: Armor toughness reduces the effectiveness of high damage hits. The effective armor value is armor + 4 toughness.
source: minecraft.wiki (cleaned)
source_url: https://minecraft.wiki/w/Damage#Toughness
license: CC BY-SA 3.0
tier: secondary
--- content ---
Armor toughness reduces the effectiveness of high damage hits. The effective armor value is `armor + 4 * toughness`.
--- end ---

=== SECTION 4 ===
path: Damage > Armor defense > Protection enchantment
section: Armor defense > Protection enchantment
anchor: Protection_enchantment
depth: 2
lines: 3
summary: Protection reduces damage by 4% per level.
source: minecraft.wiki (cleaned)
source_url: https://minecraft.wiki/w/Damage#Protection_enchantment
license: CC BY-SA 3.0
tier: secondary
--- content ---
- Protection reduces damage by 4% per level.
- The cap is 80% at level 20.
1. Blast protection is additive with protection.
--- end ---

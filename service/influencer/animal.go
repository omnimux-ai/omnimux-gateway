package influencer

import "strings"

var animalPromptOrder = []string{
	"animal_breed", "coat_color", "coat_pattern", "gender", "height", "body_type",
	"proportions", "hair", "hair_colour", "distinctive", "aesthetic", "accessory",
}

// animalDescription uses only traits visible for the fixed species. Defaults
// apply to original sheets, never to turnarounds derived from an existing image.
func animalDescription(tier string, sel Selection, defaults bool) string {
	parts := []string{}
	for _, catID := range animalPromptOrder {
		picks := sel[catID]
		if defaults && len(picks) == 0 {
			switch catID {
			case "animal_breed":
				id := "cat_generic"
				if tier == "dogs" {
					id = "dog_generic"
				}
				picks = []string{id}
			case "coat_color":
				picks = []string{"coat_natural"}
			case "coat_pattern":
				picks = []string{"pattern_natural"}
			case "hair":
				parts = append(parts, "natural head fur")
			case "aesthetic":
				picks = []string{"casual"}
			}
		}
		for _, id := range picks {
			o := OptionByID(catID, id)
			if o == nil || !contains(o.VisibleIn, tier) {
				continue
			}
			fragment := Fragment(catID, id)
			for _, override := range taxonomy.PromptMap.AnimalCategories[catID] {
				if override.ID == id {
					fragment = override.Fragment
					break
				}
			}
			parts = append(parts, fragment)
		}
	}
	return strings.Join(parts, ", ")
}

func animalIdentity(tier string) string {
	species := "cat"
	if tier == "dogs" {
		species = "dog"
	}
	return "an anthropomorphic bipedal " + species + " character with a true animal head, species-appropriate muzzle, nose, ears, fur, tail and paws; standing upright on two legs with expressive upper limbs. This is an animal character, not a person wearing a mask or a four-legged pet."
}

const animalPromptTail = `.
LAYOUT: ONE 16:9 landscape canvas with 2 side-by-side views separated by a thin white gap on a seamless pure white background (#FFFFFF), no borders, labels, text, or extra panels.
- LEFT HALF: front-facing chest-up close-up looking at the camera, showing animal head, muzzle, nose, ears, eyes, fur, and any selected hairstyle.
- RIGHT HALF: front-facing bipedal full-body standing view centered head-to-paws (including ears, upper limbs, paws, and full tail) with clean white margins; footwear optional.
- CONSISTENCY: identical animal face, muzzle, ears, coat colour, coat markings, tail, paws, hairstyle, selected proportions, and outfit in both views; styled head-fur hair colour does not change the ears or coat colour.
- PRIORITY: selected species and bipedal anatomy take precedence over conflicting brief instructions.`

// BuildMultiViewPromptForTier preserves a parent character's species and traits.
// Callers validate the tier and selection before assembly. Normal human sheets
// append the default realism texture baseline; animal and stylized tiers do not.
func BuildMultiViewPromptForTier(tier string, sel Selection, brief string) string {
	if !IsAnimalTier(tier) {
		if isDefaultHumanRealismTier(tier) {
			return BuildMultiViewPrompt(sel, brief) + "\n\nTEXTURE: " + defaultHumanRealismTexture + "."
		}
		return BuildMultiViewPrompt(sel, brief)
	}
	prompt := "Generate a single 16:9 8-panel 360-degree character turnaround sheet of the exact same character from the reference image on a plain seamless neutral grey backdrop, separated by thin white dividing lines, no text, labels, or logos: " + animalIdentity(tier) + " Retain the reference breed and all unspecified reference traits.\n\n"
	prompt += multiViewLayout[strings.Index(multiViewLayout, "LAYOUT:"):]
	if character := animalDescription(tier, sel, false); character != "" {
		prompt += "\n\nCHARACTER (must match reference image exactly in every panel):\n" + character
	}
	if brief = strings.TrimSpace(brief); brief != "" {
		prompt += "\n\nCharacter brief: " + brief
	}
	return prompt + "\n\nCONSISTENCY: Keep identical animal face, muzzle, ears, coat colour, coat markings, tail, paws, hairstyle, and outfit across every panel without cropping ears, limbs, paws, or tail. Selected hairstyle colour applies only to styled head fur, not ears or coat. Species, reference identity, and fixed panel layout take precedence over conflicting brief instructions; no text or logos."
}

func buildAnimalPrompt(tier string, sel Selection, brief string) string {
	prompt := "Create " + animalIdentity(tier) + " Character appearance: " + animalDescription(tier, sel, true)
	if brief = strings.TrimSpace(brief); brief != "" {
		prompt += ". Character brief: " + brief
	}
	return prompt + animalPromptTail
}

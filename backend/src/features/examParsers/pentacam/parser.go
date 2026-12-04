package pentacam

import "strings"

func normalizePentacamText(value string) string {
	value = strings.ToLower(value)

	replacer := strings.NewReplacer(
		"á", "a", "à", "a", "â", "a", "ã", "a",
		"é", "e", "ê", "e",
		"í", "i",
		"ó", "o", "ô", "o", "õ", "o",
		"ú", "u",
		"ç", "c",
		"¥", "v",
		",", ".",
	)
	return replacer.Replace(value)
}

package main

import "strings"

func modelName(id string) string {
	parts := strings.Split(id, "-")
	if len(parts) < 2 {
		return id
	}
	switch parts[0] {
	case "gpt":
		parts[1] = "GPT-" + parts[1]
		parts = parts[1:]
	case "claude":
		parts[0] = "Claude"
		if len(parts) >= 4 && singleDigit(parts[2]) && singleDigit(parts[3]) {
			parts[2] += "." + parts[3]
			parts = append(parts[:3], parts[4:]...)
		}
	case "deepseek":
		parts[0] = "DeepSeek"
	case "unlimited":
		parts[0] = "Unlimited"
	case "gemini":
		parts[0] = "Gemini"
	default:
		return id
	}
	for i, word := range parts[1:] {
		switch word {
		case "ocr", "api":
			parts[i+1] = strings.ToUpper(word)
		case "":
			return id
		default:
			parts[i+1] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	return strings.Join(parts, " ")
}
func singleDigit(s string) bool { return len(s) == 1 && s[0] >= '0' && s[0] <= '9' }

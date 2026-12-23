package ui

func hasButton(items []pauseItem, id string) bool {
	for _, it := range items {
		if it.id == id {
			return true
		}
	}
	return false
}

func hasSetting(items []settingItem, id string) bool {
	for _, it := range items {
		if it.id == id {
			return true
		}
	}
	return false
}

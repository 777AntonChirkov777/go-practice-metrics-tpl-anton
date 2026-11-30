package config

func setIf[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func allFlags(string) bool {
	return true
}

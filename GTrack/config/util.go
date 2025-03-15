package config

import "strings"

func InitConfig(cfgInitializing bool) {
	if cfgInitializing {
		BoolGiveUpWhenCallGraphIsInaccurate = true
	}
}

func IsInterestingProject(path string) bool {
	strs := strings.Split(path, "/")
	for _, project := range InterestingProgram {
		if project == strs[len(strs)-1] {
			return true
		}
	}
	return false
}

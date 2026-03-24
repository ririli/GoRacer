package util

import (
	"GoRacer/GoRacer/derivationtree"
	"reflect"
)

func CompareTwoMaps(map1 map[*derivationtree.Goroutine]*derivationtree.Goroutine, map2 map[*derivationtree.Goroutine]*derivationtree.Goroutine) bool {
	// reflect.DeepEqual will compare two values. Comparison of slice, maps or pointers will be handled recursively
	return reflect.DeepEqual(map1, map2)
}

package pointer

import (
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/tools/go/mypointer"
)

func mergeAlias(vecInstValue []*instinfo.StOpValue, stPtrResult *mypointer.Result) map[mypointer.Label][]*instinfo.StOpValue {
	result := make(map[mypointer.Label][]*instinfo.StOpValue)
	for _, instValue := range vecInstValue {
		labels := stPtrResult.Queries[instValue.Value].PointsTo().Labels()
		for _, label := range labels {
			_, ok := result[*label]
			if ok {
				result[*label] = append(result[*label], instValue)
			} else {
				result[*label] = []*instinfo.StOpValue{instValue}
			}
		}
	}
	return result
}

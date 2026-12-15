package pointer

import (
	"GoRacer/GoRacer/analysis/objectflow"
	"GoRacer/GoRacer/instinfo"
)

func mergeAlias(vecInstValue []*instinfo.StOpValue, stPtrResult *objectflow.Result) map[objectflow.Label][]*instinfo.StOpValue {
	result := make(map[objectflow.Label][]*instinfo.StOpValue)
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

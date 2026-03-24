package happensbefore

import (
	"GoRacer/GoRacer/tools/go/ssa"
)

func PreviousCaclu(loads []ssa.Instruction, stores []ssa.Instruction) (map[*ssa.Function]int, map[*ssa.Function][]map[ssa.Instruction]string) {
	result := make(map[*ssa.Function][]map[ssa.Instruction]string)
	funcInt := make(map[*ssa.Function]int) // 保存function中含有的store语句的数量

	for _, load := range loads {
		tmp := make(map[ssa.Instruction]string)
		tmp[load] = "load"
		result[load.Parent()] = append(result[load.Parent()], tmp)
	}

	for _, store := range stores {
		tmp := make(map[ssa.Instruction]string)
		tmp[store] = "store"
		funcInt[store.Parent()]++
		result[store.Parent()] = append(result[store.Parent()], tmp)
	}

	return funcInt, result
}

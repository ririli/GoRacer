package util

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/ssa"
	"fmt"
	"go/token"
	"os"
	"regexp"
	"strings"
)

func IsFuncInVec(fun *ssa.Function, vec []*ssa.Function) bool {
	for _, fn := range vec {
		if fn == fun {
			return true
		}
	}

	return false
}

func VecFnForVecInst(vecInst []ssa.Instruction) []*ssa.Function {
	var result []*ssa.Function

	mapFn := make(map[*ssa.Function]struct{})
	for _, inst := range vecInst {
		mapFn[inst.Parent()] = struct{}{}
	}

	for fn, _ := range mapFn {
		result = append(result, fn)
	}

	return result
}

// 判断字符串是否包含特定格式
func FilterString(str string) bool {
	// 获取当前环境的 GOPATH
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		fmt.Println("GOPATH environment variable is not set.")
		return false
	}

	// 检查是否包含类似 go1.17.1/go 的格式
	goVersionPattern := regexp.MustCompile(`go\d+\.\d+\.\d+/go`)
	if goVersionPattern.MatchString(str) {
		return true
	}

	// 检查是否包含 gopath/pkg 的格式
	pkgPath := strings.TrimSuffix(gopath, "/") + "/pkg"
	if strings.Contains(str, pkgPath) {
		return true
	}

	//vendor
	if strings.Contains(str, "vendor") {
		return true
	}
	return false
}

//
func CheckPos(inst ssa.Instruction) bool {

	pos := config.Prog.Fset.Position(inst.Pos())
	filename := pos.Filename
	line := pos.Line
	instString, err := ReadFileLine(filename, line)
	if err != nil {
		panic(err)
	}
	str1 := strings.Split(instString, ".Logf(")[0]
	str2 := strings.Split(str1, ".")
	if strings.Contains(str2[len(str2)-1], "t") {
		return true
	} else {
		return false
	}
}

func PosInst(inst ssa.Instruction) token.Position {
	return config.Prog.Fset.Position(inst.Pos())
}
func PosFunc(function *ssa.Function) token.Position {
	return config.Prog.Fset.Position(function.Pos())
}
func Pos(pos token.Pos) token.Position {
	return config.Prog.Fset.Position(pos)
}

func DelDupInst(insts []ssa.Instruction) []ssa.Instruction {
	m := make(map[token.Position]struct{})
	res := insts[:0]
	for _, inst := range insts {
		pos := PosInst(inst)
		if _, ok := m[pos]; !ok {
			m[pos] = struct{}{}
			res = append(res, inst)
		}
	}
	return res
}

package config

import (
	"bufio"
	"io/ioutil"
	"os"
	"path/filepath"

	"strings"
)

type PkgPath struct {
	StrPath         string
	VecChildrenPath []PkgPath //[] string
	NumSend         int
	NumAdd          int
}

type PathStat struct {
	StrPath string
	NumSend int
	NumAdd  int
}

// MatchLastSegment 判断两个字符串最右侧的部分是否contain
func MatchLastSegment(s1, s2 string) bool {
	// 获取字符串最后一部分
	getLastPart := func(s string) string {
		idx := strings.LastIndex(s, "/")
		if idx == -1 {
			return s
		}
		return s[idx+1:]
	}

	return strings.Contains(s1, getLastPart(s2))
	//return getLastPart(s1) == getLastPart(s2)
}
func IsPathIncluded(strPath string) bool {
	//fmt.Println(strPath, "----", StrRelativePath)
	if (strings.Contains(strPath, StrRelativePath) || MatchLastSegment(strPath, StrRelativePath)) && !MapExcludePaths[strPath] { //change
		//fmt.Println(strPath, "----", StrRelativePath)
		return true
	}

	return false

}

func ListAllPkgPaths() []string { //change
	var strRoot string
	if !BoolGoMod {
		strRoot = StrAbsolutePath + StrRelativePath
	} else {
		strRoot = StrModAbsPath
	}
	//	strRoot := StrAbsolutePath + StrRelativePath
	//strRoot := "/home/lc/Desktop/goProjects/src/GoRacer/GoRacer/testdata/goBench/src/nonblocking/grpc"
	var vecPkgPaths []string

	//fmt.Println(strRoot)

	err := filepath.Walk(strRoot, func(path string, info os.FileInfo, err error) error {
		if info == nil {
			return nil
		}
		if MapExcludePaths[path] || info.IsDir() == false {
			return nil
		}
		fInfos, err := ioutil.ReadDir(path)
		if err != nil {
			return nil
		}

		flag := false
		for _, finfo := range fInfos {
			if strings.HasSuffix(finfo.Name(), ".go") {
				flag = true
				break
			}
		}
		if !flag {
			return nil
		}

		if path == strRoot {
			return nil
		}

		vecPkgPaths = append(vecPkgPaths, path)
		return nil
	})

	if err != nil {
		panic(err)
	}

	return vecPkgPaths
}

func CountOccurrenceFile(strFileName string, strQuery string) int {

	file, err := os.Open(strFileName)
	defer file.Close()

	if err != nil {
		return 0
	}

	total := 0

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), strQuery) {
			total++
		}
	}

	return total
}

func CountOccurrenceRecursive(strRootPath string, strQuery string) int {

	total := 0

	err := filepath.Walk(strRootPath, func(path string, file os.FileInfo, err error) error {
		if !file.IsDir() {
			total += CountOccurrenceFile(path, strQuery)
		}
		return nil
	})

	if err != nil {
		return 0
	}

	return total
}

func ListWorthyPaths() (wPaths []PkgPath) {

	wPaths = *new([]PkgPath)
	vecPathStats := *new([]PathStat)

	vecPkgPaths := ListAllPkgPaths()

	for _, path := range vecPkgPaths {
		numSend := CountOccurrenceRecursive(path, "<-")    // related with Channel
		numAdd := CountOccurrenceRecursive(path, ".Add()") // related with WaitGroup

		pathStat := PathStat{
			path,
			numSend,
			numAdd,
		}
		vecPathStats = append(vecPathStats, pathStat)
	}

outer:
	for _, pathStat := range vecPathStats {

		index := 0

		for index < len(wPaths) {
			if strings.HasPrefix(pathStat.StrPath, wPaths[index].StrPath) { //this path is a child of an existing path in worthy_paths
				newPkgPath := PkgPath{
					StrPath:         pathStat.StrPath,
					VecChildrenPath: []PkgPath{},
					NumSend:         0,
					NumAdd:          0,
				}

				wPaths[index].VecChildrenPath = append(wPaths[index].VecChildrenPath, newPkgPath)

				continue outer
			}

			if strings.HasPrefix(wPaths[index].StrPath, pathStat.StrPath) { //this path is a parent of an existing path in worthy_paths
				break
			}

			index += 1
		}

		newPkgPath := PkgPath{
			StrPath:         pathStat.StrPath,
			VecChildrenPath: []PkgPath{},
			NumSend:         0,
			NumAdd:          0,
		}

		if index < len(wPaths) {
			newPkgPath.VecChildrenPath = append(newPkgPath.VecChildrenPath, wPaths[index])
			for _, str := range wPaths[index].VecChildrenPath {
				newPkgPath.VecChildrenPath = append(newPkgPath.VecChildrenPath, str)
			}
		}

		wPaths = append(wPaths, newPkgPath)
	}

	for index := range wPaths {
		wPaths[index].NumSend = CountOccurrenceRecursive(wPaths[index].StrPath, "<-")
		wPaths[index].NumAdd = CountOccurrenceRecursive(wPaths[index].StrPath, ".Add()")
		wPaths[index].StrPath = strings.ReplaceAll(wPaths[index].StrPath, StrAbsolutePath, "")

		for j := range wPaths[index].VecChildrenPath {
			wPaths[index].VecChildrenPath[j].NumSend = CountOccurrenceRecursive(wPaths[index].VecChildrenPath[j].StrPath, "<-")
			wPaths[index].VecChildrenPath[j].NumAdd = CountOccurrenceRecursive(wPaths[index].VecChildrenPath[j].StrPath, ".Add()")
			wPaths[index].VecChildrenPath[j].StrPath = strings.ReplaceAll(wPaths[index].VecChildrenPath[j].StrPath, StrAbsolutePath, "")
		}
	}

	return
}

var ExcludingPath = [8]string{
	"/cockroach/pkg/ccl/sqlitelogictestccl",
	"cockroach/pkg/cli/exit",
	"cockroach/pkg/cmd/prereqs/testdata/src/example.com/test",
	"cockroach/pkg/cmd",
	"cockroach/pkg/roachprod/vm",
	"go/src/cmd/vet/testdata/testingpkg",
	"go/src/go/build/testdata/doc",
	"moby/integration/plugin",
}

func IsExcludingPath(path string) bool {
	for i := 0; i < 8; i++ {
		var excludingPath = ExcludingPath[i]
		if strings.Contains(path, excludingPath) {
			return true
		}
	}
	return false
}

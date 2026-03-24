package util

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/ssa"
	"fmt"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/system-pclub/GCatch/GCatch/util" //!!!!!!!!
)

func ReportStructFieldRace(inst1, inst2, instGo ssa.Instruction, fieldType string, fieldName string, buggyType string) {

	instPosition1 := config.Prog.Fset.Position(inst1.Pos())
	str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

	str2 := ""
	if inst2 != nil {
		instPosition2 := config.Prog.Fset.Position(inst2.Pos())
		str2 = instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
	}

	str3 := ""
	if instGo != nil {
		instPosition3 := config.Prog.Fset.Position(instGo.Pos())
		str3 = instPosition3.Filename + ":" + strconv.Itoa(instPosition3.Line)
	}
	if FilterString(str1) || FilterString(str2) || FilterString(str3) {
		return
	}
	config.BugIndexMu.Lock()
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	config.BugIndex++
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()

	switch buggyType {
	case "NRRW":
		fmt.Fprint(writer, "]----------\n\tType: Repeated Field Usage \tReason: a field in a structure is repeatedly write and read by anonymous goroutine.\n")
		fmt.Fprint(writer, "\tStructure:", fieldType, "\tField:", fieldName, "\n")

		if IsLoadInst(fieldName, inst1) {
			fmt.Fprint(writer, "\tWhere it is Reading:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)

		} else {
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		if IsLoadInst(fieldName, inst2) {
			fmt.Fprint(writer, "\tWhere it is Reading:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)

		} else {
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}

		fmt.Fprint(writer, "\tWhere it is calling:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str3)

	case "NCom":
		fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: a field in a structure has two conflicting statements.\n")
		fmt.Fprint(writer, "\tStructure: ", fieldType, "\tField: ", fieldName, "\n")

		if IsLoadInst(fieldName, inst1) {
			fmt.Fprint(writer, "\tWhere it is Reading:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)

		} else {
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		if IsLoadInst(fieldName, inst2) {
			fmt.Fprint(writer, "\tWhere it is Reading:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)

		} else {
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}

	case "Com":
		fmt.Fprint(writer, "]----------\n\tType: Inconsistent Field Protection \tReason: a field in a structure is sometimes protected by Mutex, but sometimes unprotected.\n")
		fmt.Fprint(writer, "\tStructure:", fieldType, "\tField:", fieldName, "\n")

		fmt.Fprint(writer, "\tWhere it is unprotected:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str1, "\n")

		fmt.Fprint(writer, "\tWhere it is protected:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str2, "\n")

	case "Self":
		fmt.Fprint(writer, "]----------\n\tType: Repeated Field Usage \tReason: a field in a structure is repeatedly write by goroutine.\n")
		fmt.Fprint(writer, "\tStructure:", fieldType, "\tField:", fieldName, "\n")

		fmt.Fprint(writer, "\tWhere it is used:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str1, "\n")

		fmt.Fprint(writer, "\tWhere it is called:\n")
		fmt.Fprint(writer, "\t\tCall at: ", str3, "\n")

	case "ChanNil":
		fmt.Fprint(writer, "]----------\n\tType: Data Race + Panic: runtime error \tReason: invalid memory address or nil pointer dereference.\n")
		fmt.Fprint(writer, "\tStructure:", fieldType, "\tField:", fieldName, "\n")

		fmt.Fprint(writer, "\tWhere it is setting nil:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str1, "\n")

		fmt.Fprint(writer, "\tWhere it is used:\n")
		fmt.Fprint(writer, "\t\tCall at: ", str2, "\n")
	case "tParallel":
		fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The field \"", fieldName, "\"  has two conflicting statements related to t.Parallel().\n")

		switch inst1.(type) {
		case *ssa.UnOp:
			if inst1.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str1)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		switch inst2.(type) {
		case *ssa.UnOp:
			if inst2.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str2)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}
	}
}

func ReportGlobalRace(inst1, inst2, instGo ssa.Instruction, globalName string, buggyType string) {
	//fmt.Fprintln(writer,"inst1: ", inst1, config.Prog.Fset.Position(inst1.Pos()))
	//fmt.Fprintln(writer,"inst2: ", inst2, config.Prog.Fset.Position(inst2.Pos()))
	instPosition1 := config.Prog.Fset.Position(inst1.Pos())
	str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

	str2 := ""
	if inst2 != nil {
		instPosition2 := config.Prog.Fset.Position(inst2.Pos())
		str2 = instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
	}

	str3 := ""
	if instGo != nil {
		instPosition3 := config.Prog.Fset.Position(instGo.Pos())
		str3 = instPosition3.Filename + ":" + strconv.Itoa(instPosition3.Line)
	}
	if FilterString(str1) || FilterString(str2) || FilterString(str3) {
		return
	}
	config.BugIndexMu.Lock()
	config.BugIndex++
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()

	switch buggyType {
	case "NRRW":
		fmt.Fprint(writer, "]----------\n\tType: Repeated Variable Usage \tReason: The field \"", globalName, "\" is repeatedly write and read by anonymous goroutine.\n")

		switch inst1.(type) {
		case *ssa.UnOp:
			if inst1.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str1)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		switch inst2.(type) {
		case *ssa.UnOp:
			if inst2.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str2)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}

		fmt.Fprint(writer, "\tWhere it is calling:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str3)

	case "NCom":
		fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The field \"", globalName, "\"  has two conflicting statements.\n")

		switch inst1.(type) {
		case *ssa.UnOp:
			if inst1.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str1)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		switch inst2.(type) {
		case *ssa.UnOp:
			if inst2.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str2)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}
	case "tParallel":
		fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The field \"", globalName, "\"  has two conflicting statements related to t.Parallel().\n")

		switch inst1.(type) {
		case *ssa.UnOp:
			if inst1.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str1)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str1)
		}

		switch inst2.(type) {
		case *ssa.UnOp:
			if inst2.(*ssa.UnOp).Op == token.MUL {
				fmt.Fprint(writer, "\tWhere it is Reading:\n")
				fmt.Fprintln(writer, "\t\tInst at:", str2)
			}

		case *ssa.Store:
			fmt.Fprint(writer, "\tWhere it is Writing:\n")
			fmt.Fprintln(writer, "\t\tInst at:", str2)
		}
	case "Com":
		fmt.Fprint(writer, "]----------\n\tType: Inconsistent Field Protection \tReason: The field \"", globalName, "\"  is sometimes protected by Mutex, but sometimes unprotected.\n")

		fmt.Fprint(writer, "\tWhere it is unprotected:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str1, "\n")

		fmt.Fprint(writer, "\tWhere it is protected:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str2, "\n")

	case "Self":
		fmt.Fprint(writer, "]----------\n\tType: Repeated Field Usage \tReason: The field \"", globalName, "\"  is repeatedly write by goroutine.\n")

		fmt.Fprint(writer, "\tWhere it is used:\n")
		fmt.Fprint(writer, "\t\tInst at: ", str1, "\n")

		fmt.Fprint(writer, "\tWhere it is called:\n")
		fmt.Fprint(writer, "\t\tCall at: ", str3, "\n")
	}
}

func ReportAnonRace(name string, inst1, inst2 ssa.Instruction) {
	instPosition1 := config.Prog.Fset.Position(inst1.Pos())
	str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

	instPosition2 := config.Prog.Fset.Position(inst2.Pos())
	str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
	if FilterString(str1) || FilterString(str2) {
		return
	}
	config.BugIndexMu.Lock()
	config.BugIndex++
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()

	fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The field \"", name, "\" has two conflicting statements.\n")
	switch inst1.(type) {
	case *ssa.Store:
		fmt.Fprint(writer, "\tWhere it is writing:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str1)
	case *ssa.UnOp:
		fmt.Fprint(writer, "\tWhere it is reading:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str1)
	}

	switch inst2.(type) {
	case *ssa.Store:
		fmt.Fprint(writer, "\tWhere it is writing:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str2)
	case *ssa.UnOp:
		fmt.Fprint(writer, "\tWhere it is reading:\n")
		fmt.Fprintln(writer, "\t\tInst at:", str2)
	}
}
func IsLoadInst(fieldName string, instr ssa.Instruction) bool {
	typeStr := ""
	switch instr.(type) {
	case *ssa.UnOp:
		if instr.(*ssa.UnOp).Op == token.MUL {
			return true
		}

	case *ssa.FieldAddr:
		fd := instr.(*ssa.FieldAddr)
		for _, referrer := range *fd.Referrers() {
			instPosition := config.Prog.Fset.Position(referrer.Pos())
			filename := instPosition.Filename
			line := instPosition.Line
			if line < 1 {
				continue
			}

			str, err := util.ReadFileLine(filename, line)
			if err != nil {
				panic(err)
			}

			if strings.Contains(str, "make(") {
				continue
			}

			switch referrer.(type) {
			// case1: ssa.UnOp
			case *ssa.UnOp: // delete()、len()
				// fmt.Fprintln(referrer, j.Program.SSA.Fset.Position(referrer.Pos()))
				if isFieldCalling(str, fieldName) { // such as: fieldName.method()
					//fmt.Fprintln(fSet.Position(referrer.Pos()))
					//return true
					typeStr += "load"

				} else if isFieldUsage(str, fieldName) { // such as: (f.fieldName) || f.fieldName || (f.fieldName, d)
					if strings.Contains(str, "{") && strings.Contains(str, ": ") && strings.Index(str, ": ") < strings.Index(str, fieldName) { // {F: f.field,} //change
						typeStr += "load"
					} else if strings.Contains(str, ",") && strings.Index(str, ",") > strings.Index(str, fieldName) { // such as: (f.fieldName, d)
						//fmt.Fprintln(fSet.Position(referrer.Pos()))
						//return false
						typeStr += "store"
					} else { // such as: (f.fieldName) || f.fieldName
						// fmt.Fprintln(referrer, fSet.Position(referrer.Pos()))
						//return true
						typeStr += "load"
					}

				} else {
					if referrer.(*ssa.UnOp).Op.String() == "*" {
						//fmt.Fprintln(fSet.Position(referrer.Pos()))
						//return true
						typeStr += "load"
					}
				}
			case *ssa.Store:
				typeStr += "store"

			//case3: 调用官方提供的函数  // 按照查找到的函数，根据其实际意义，赋予唯一的意义，即: store/load
			case *ssa.Call:
				call := referrer.(*ssa.Call)
				if call.Call.Signature().Recv() != nil {
					continue
				}

				for fnName, fnType := range config.AtomicFunctions {
					if strings.Contains(referrer.String(), fnName) {
						if fnType == "load" {
							//return true
							typeStr += "load"
						} else {
							//return false
							typeStr += "store"
						}
					}
				}

			//case4: fieldName usage
			case *ssa.FieldAddr:
				fieldAddr := referrer.(*ssa.FieldAddr)
				IsLoadInst(fieldName, fieldAddr)
			}
		}
	}
	//return false
	if strings.Contains(typeStr, "store") {
		return false
	}
	return true
}

// 判断是不是field 对一个函数的调用， 即：c.Fake.Invokes()
func isFieldCalling(strSameLine string, fieldName string) bool {
	indexField := strings.Index(strSameLine, fieldName+".") // 找到是不是该 field 的调用
	if indexField == -1 {
		return false
	}

	indexCall := strings.Index(strSameLine[indexField:], "(") // 找到被调用的函数的左括号
	if indexCall == -1 {
		return false
	}

	for i := indexField; i < indexCall; i++ {
		if strSameLine[i] == ' ' {
			return false
		}
	}

	return true
}

// 判断是不是 field 的使用
func isFieldUsage(strSameLine string, fieldName string) bool {
	return strings.Contains(strSameLine, "."+fieldName)
}

// WriteToDesktopFile 将字符串追加写入桌面文本文件（自动换行）
func WriteToDesktopFile(content string) error {
	// 获取用户主目录
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("获取用户目录失败: %v", err)
	}

	// 构建桌面文件路径
	desktopPath := filepath.Join(homeDir, "Desktop", "output.txt")

	// 以追加模式打开文件（不存在则创建）
	file, err := os.OpenFile(desktopPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("打开文件失败: %v", err)
	}
	defer file.Close()

	// 写入内容并添加换行符
	if _, err := file.WriteString(content + "\n"); err != nil {
		return fmt.Errorf("写入文件失败: %v", err)
	}

	return nil
}

// 初始化报告文件（在main函数开始时调用）
func InitReportFile(txtName string, subF string) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("获取用户主目录失败: %v", err)
	}

	filePath := filepath.Join(homeDir, "Desktop/GoRacerResult/"+subF, txtName)

	config.BugIndexMu.Lock()
	defer config.BugIndexMu.Unlock()

	// 以追加模式打开文件
	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %v", err)
	}

	config.ReportFile = f
	return nil
}

// CreateDesktopTxtFile 在桌面指定文件夹及其子文件夹中创建txt文件
// 参数：
//   folderName - 桌面上的父文件夹名称（如 "myfolder"）
//   subFolder  - 父文件夹中的子文件夹名称（如 "subfolder"，可为空）
//   fileName   - 要创建的txt文件名（如 "myfile.txt"）
// 返回值：
//   error - 成功返回nil，失败返回详细错误信息
func CreateDesktopTxtFile(folderName, subFolder, fileName string) error {
	// 获取用户主目录
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("获取用户主目录失败: %v", err)
	}

	// 构建完整路径（自动处理路径分隔符和空目录名）
	desktopPath := filepath.Join(homeDir, "Desktop", folderName, subFolder)
	filePath := filepath.Join(desktopPath, fileName)

	// 创建目标文件夹（递归创建多级目录）
	if err := os.MkdirAll(desktopPath, 0755); err != nil {
		return fmt.Errorf("创建文件夹失败: %v", err)
	}

	// 创建并关闭文件
	file, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("创建文件失败: %v", err)
	}
	defer file.Close()

	return nil
}

// CreateDesktopTxtFile 在桌面指定文件夹中创建txt文件
// 参数：
//   folderName - 桌面上的文件夹名称（如 "myfolder"）
//   fileName   - 要创建的txt文件名（如 "myfile.txt"）
// 返回值：
//   error - 成功返回nil，失败返回详细错误信息
//func CreateDesktopTxtFile(folderName, fileName string) error {
//	// 获取用户主目录
//	homeDir, err := os.UserHomeDir()
//	if err != nil {
//		return fmt.Errorf("获取用户主目录失败: %v", err)
//	}
//
//	// 构建完整路径（自动处理路径分隔符）
//	desktopPath := filepath.Join(homeDir, "Desktop", folderName)
//	filePath := filepath.Join(desktopPath, fileName)
//
//	// 创建目标文件夹（如果不存在）
//	if err := os.MkdirAll(desktopPath, 0755); err != nil {
//		return fmt.Errorf("创建文件夹失败: %v", err)
//	}
//
//	// 创建并立即关闭文件（仅创建空文件）
//	file, err := os.Create(filePath)
//	if err != nil {
//		return fmt.Errorf("创建文件失败: %v", err)
//	}
//	defer file.Close()
//
//	return nil
//}

// GenerateSafeFileName 生成符合规范的带时间戳文件名
// 参数：
//   input - 原始输入字符串（如 "report"）
// 返回值：
//   string - 格式为 {clean_input}_YYYYMMDDHHmm.txt 的安全文件名
func GenerateSafeFileName(input string) string {
	// 1. 清理非法字符（只保留字母数字、下划线和短横线）
	re := regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	cleanStr := re.ReplaceAllString(input, "_")

	// 2. 去除首尾的特殊字符
	cleanStr = strings.Trim(cleanStr, "_-")

	// 3. 生成时间戳（格式：年月日时分）
	timestamp := time.Now().Format("200601021504") // YYYYMMDDHHmm

	// 4. 拼接最终文件名
	var finalName string
	if cleanStr == "" {
		finalName = fmt.Sprintf("%s.txt", timestamp)
	} else {
		finalName = fmt.Sprintf("%s_%s.txt", cleanStr, timestamp)
	}

	// 5. 处理极端情况（长度超过255）
	if len(finalName) > 255 {
		finalName = finalName[:255]
	}

	return finalName
}

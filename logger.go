package fun

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	PanicLevel uint8 = iota
	ErrorLevel
	WarnLevel
	InfoLevel
	DebugLevel
	TraceLevel
)

var logChan = make(chan string, 100)

const (
	TerminalMode uint8 = iota
	FileMode
)

var logMutex sync.Mutex // 串行化实际写出（后台 worker 与通道满时的同步兜底）

var loggerMu sync.RWMutex // 保护 logger 配置的读写，消除 ConfigLogger 数据竞争

type Logger struct {
	Level          uint8
	Mode           uint8
	MaxSizeFile    uint8  //文件最大大小(MB)
	MaxNumberFiles uint64 //文件最多数量
	ExpireLogsDays uint8  //文件保留时间
	LogFilePath    string
}

var logger Logger = Logger{
	Level:          TraceLevel,
	Mode:           TerminalMode,
	MaxSizeFile:    0,
	MaxNumberFiles: 0,
	ExpireLogsDays: 0,
	LogFilePath:    "../log",
}

func init() {
	go deleteLogWorker()
	go logWriterWorker()
}

func logWriterWorker() {
	for text := range logChan {
		writeLog(text)
	}
}

func deleteLogWorker() {
	cleanupExpiredLogs()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		cleanupExpiredLogs()
	}
}

func currentLogger() Logger {
	loggerMu.RLock()
	defer loggerMu.RUnlock()
	return logger
}

const logDateLayout = "2006-01-02"

func logDir(cfg Logger) string {
	if cfg.LogFilePath == "" {
		return "./log"
	}
	return cfg.LogFilePath
}

// fileLogSink 只由持有 logMutex 的写入者访问。
type fileLogSink struct {
	file *os.File
	day  int
	size int64
}

var fileSink fileLogSink
var reuseLogFile bool // 受 logMutex 保护

func (s *fileLogSink) reset() {
	if s.file != nil {
		_ = s.file.Close()
	}
	*s = fileLogSink{}
}

func writeLog(text string) {
	logMutex.Lock()
	defer logMutex.Unlock()
	cfg := currentLogger()
	if cfg.Mode == FileMode {
		fileSink.write(cfg, reuseLogFile, time.Now(), text)
	} else {
		fmt.Println(text)
	}
}

func cleanupExpiredLogs() {
	logMutex.Lock()
	defer logMutex.Unlock()
	cfg := currentLogger()
	if cfg.Mode != FileMode || cfg.ExpireLogsDays == 0 {
		return
	}
	dir := logDir(cfg)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	threshold := time.Now().Add(-time.Duration(cfg.ExpireLogsDays) * 24 * time.Hour)
	for _, entry := range entries {
		if info, ok := managedLog(entry); ok && info.date.Before(threshold) {
			path := filepath.Join(dir, info.name)
			if fileSink.file != nil && fileSink.file.Name() == path {
				fileSink.reset()
			}
			_ = os.Remove(path)
		}
	}
}

type logFileInfo struct {
	name  string
	date  time.Time
	index int
}

// 仅识别本框架管理的普通日志文件，不操作目录、链接或未知文件。
func managedLog(entry os.DirEntry) (logFileInfo, bool) {
	if !entry.Type().IsRegular() {
		return logFileInfo{}, false
	}
	date, suffix, ok := strings.Cut(entry.Name(), ".log.")
	if !ok {
		return logFileInfo{}, false
	}
	t, err := time.ParseInLocation(logDateLayout, date, time.Local)
	if err != nil {
		return logFileInfo{}, false
	}
	index, err := strconv.Atoi(suffix)
	if err != nil || index <= 0 || index == int(^uint(0)>>1) || strconv.Itoa(index) != suffix {
		return logFileInfo{}, false
	}
	return logFileInfo{entry.Name(), t, index}, true
}

func (s *fileLogSink) write(cfg Logger, reuse bool, now time.Time, text string) {
	lineSize := int64(len(text)) + 1
	limit := int64(cfg.MaxSizeFile) << 20
	day := now.Year()*1000 + now.YearDay()
	fits := func(size int64) bool { return limit == 0 || size == 0 || size+lineSize <= limit }
	if s.file != nil && (s.day != day || !fits(s.size)) {
		s.reset()
	}
	var trim []logFileInfo
	if s.file == nil {
		dir := logDir(cfg)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		date := now.Format(logDateLayout)
		prefix := date + ".log."
		var latest logFileInfo
		for _, entry := range entries {
			if cfg.MaxNumberFiles == 0 && !strings.HasPrefix(entry.Name(), prefix) {
				continue
			}
			info, ok := managedLog(entry)
			if !ok {
				continue
			}
			if cfg.MaxNumberFiles != 0 {
				trim = append(trim, info)
			}
			if strings.HasPrefix(info.name, prefix) && info.index > latest.index {
				latest = info
			}
		}
		index := latest.index
		var size int64
		if index != 0 && limit != 0 {
			if stat, err := os.Stat(filepath.Join(dir, latest.name)); err == nil {
				size = stat.Size()
			} else if !os.IsNotExist(err) {
				return
			} else {
				index = 0
			}
		}
		newFile := index == 0 || !fits(size)
		if newFile {
			index++
			size = 0
		} else {
			trim = nil
		}
		file, err := os.OpenFile(filepath.Join(dir, prefix+strconv.Itoa(index)), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return
		}
		s.file, s.day, s.size = file, day, size
	}
	path := s.file.Name()
	n, err := s.file.WriteString(text + "\n")
	s.size += int64(n)
	if !reuse || err != nil || int64(n) != lineSize {
		s.reset()
	}
	if err == nil && int64(n) == lineSize && uint64(len(trim)) >= cfg.MaxNumberFiles && len(trim) != 0 {
		trimLogs(filepath.Dir(path), path, trim, len(trim)-int(cfg.MaxNumberFiles)+1)
	}
}

func trimLogs(dir, current string, files []logFileInfo, count int) {
	sort.Slice(files, func(i, j int) bool {
		if !files[i].date.Equal(files[j].date) {
			return files[i].date.Before(files[j].date)
		}
		return files[i].index < files[j].index
	})
	for _, info := range files {
		path := filepath.Join(dir, info.name)
		if path == current {
			continue
		}
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			count--
			if count == 0 {
				return
			}
		}
	}
}

// ConfigLogger 配置日志，兼容外部文件轮转，每条日志重新打开文件。
func ConfigLogger(log Logger) {
	configLogger(log, false)
}

// ConfigLoggerWithFileReuse 复用当前日志文件句柄。目录必须独占，不能使用外部轮转。
func ConfigLoggerWithFileReuse(log Logger) {
	configLogger(log, true)
}

func configLogger(log Logger, reuse bool) {
	logMutex.Lock()
	defer logMutex.Unlock()
	fileSink.reset()
	reuseLogFile = reuse
	loggerMu.Lock()
	logger = log
	loggerMu.Unlock()
}

func getCurrentTime() string {
	return time.Now().Format("2006-01-02 15:04:05")
}

func getMethodNameLogger() string {
	pc, _, _, _ := runtime.Caller(3)
	fn := runtime.FuncForPC(pc)
	charsToRemove := []string{"(", "*", ")"}
	name := fn.Name()
	for _, char := range charsToRemove {
		name = strings.ReplaceAll(name, char, "")
	}
	funcName := "[" + padString(strings.ReplaceAll(name, "/", "."), 40) + "] "
	return funcName
}

func getLevelName(level uint8) string {
	switch level {
	case TraceLevel:
		return "TRACE"
	case DebugLevel:
		return "DEBUG"
	case InfoLevel:
		return "INFO"
	case ErrorLevel:
		return "ERROR"
	case WarnLevel:
		return "WARN"
	default:
		return "PANIC"
	}
}

func sendLogWorker(level uint8, message []any) {
	cfg := currentLogger()
	if cfg.Level >= level {
		var text1 strings.Builder
		for _, m := range message {
			var msgStr string
			var temp interface{}
			var trimmedStr string
			switch v := m.(type) {
			case string:
				err := json.Unmarshal([]byte(v), &temp)
				if err != nil {
					msgStr = fmt.Sprintf("%s", v)
					break
				}
				bs, _ := json.Marshal(&temp)
				trimmedStr = string(bs)
			case []byte:
				err := json.Unmarshal(v, &temp)
				if err != nil {
					msgStr = fmt.Sprintf("%s", v)
					break
				}
				bs, _ := json.Marshal(&temp)
				trimmedStr = string(bs)
			default:
				bs, _ := json.Marshal(v)
				err := json.Unmarshal(bs, &temp)
				if err != nil {
					msgStr = fmt.Sprintf("%v", v)
					break
				}
				trimmedStr = string(bs)
			}
			switch temp.(type) {
			case map[string]any, []any:
				v := jsontext.Value([]byte(trimmedStr))
				err := v.Indent(jsontext.WithIndent("\t"))
				if err != nil {
					return
				}
				msgStr = fmt.Sprintf("\n%s", string(v))
			default:
				msgStr = fmt.Sprintf("%v", m)
			}
			text1.WriteString(msgStr + " ")
		}
		text := "[" + getCurrentTime() + "] [" + padString(getLevelName(level), 7) + "] " + getMethodNameLogger() + text1.String()
		select {
		case logChan <- text:
		default:
			// 通道满时同步写出，不因队满丢弃；可能等待写入锁和 I/O。
			writeLog(text)
		}
	}
}

func DebugLogger(message ...any) {
	sendLogWorker(DebugLevel, message)
}

func InfoLogger(message ...any) {
	sendLogWorker(InfoLevel, message)
}

func TraceLogger(message ...any) {
	sendLogWorker(TraceLevel, message)
}

func ErrorLogger(message ...any) {
	sendLogWorker(ErrorLevel, message)
}

func WarnLogger(message ...any) {
	sendLogWorker(WarnLevel, message)
}

func PanicLogger(message ...any) {
	sendLogWorker(PanicLevel, message)
}

func padString(str string, totalLength int) string {
	return fmt.Sprintf("%-*s", totalLength, str)[0:totalLength]
}

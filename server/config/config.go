package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type Config struct {
	Host               string
	Port               int
	DataDir            string
	WebDir             string
	UploadDir          string
	LogMode            string
	JWTSecret          string
	DBPath             string
	ShowVersion        bool
	ShowHelp           bool
	ResetAdminPassword bool
	AppName            string
	RateLimit          int
	CORSOrigin         string
	LogDir             string
	LogRetentionDays   int
	LogConsole         bool
	// FnOSApp enables the fnOS unified-gateway integration. Ordinary binaries
	// and Docker deployments keep their TCP listener and never trust fnOS
	// gateway identity headers.
	FnOSApp       bool
	GatewaySocket string
	GatewayPrefix string
	// GatewayWebDir 是网关前缀版前端目录；WebDir 始终是直连版前端目录。
	GatewayWebDir string
	// DeviceType 标识部署形态（fnos|docker|空），仅用于匿名统计上报的
	// 平台分布；不参与任何业务逻辑。
	DeviceType string
	// DisableStats 关闭匿名使用统计上报（也可用环境变量 DISABLE_STATS=1）。
	DisableStats bool
}

var C Config

func Parse() Config {
	flag.StringVar(&C.Host, "host", "", "监听地址：留空=仅本机回环+局域网 IPv4（不监听 IPv6 全地址）；0.0.0.0=全部地址（含 IPv6，公网可达）；127.0.0.1=仅本机（环境变量 HOST）")
	flag.IntVar(&C.Port, "port", 8906, "服务监听端口（环境变量 PORT）")
	flag.StringVar(&C.DataDir, "data-dir", "./data", "数据目录：数据库、上传文件、日志（环境变量 DATA_DIR）")
	flag.StringVar(&C.WebDir, "web-dir", "./", "前端静态文件目录")
	flag.StringVar(&C.UploadDir, "upload-dir", "", "上传文件目录（默认 <data-dir>/uploads）")
	flag.StringVar(&C.LogMode, "logmode", "release", "日志模式：release 或 debug（环境变量 ENV）")
	flag.BoolVar(&C.ShowVersion, "version", false, "显示版本信息后退出")
	flag.BoolVar(&C.ShowHelp, "help", false, "显示帮助信息")
	flag.BoolVar(&C.ShowHelp, "h", false, "显示帮助信息")
	flag.BoolVar(&C.ResetAdminPassword, "reset-admin-password", false, "将管理员密码重置为 admin123 后退出")
	flag.IntVar(&C.RateLimit, "rate-limit", 20, "公开接口每分钟最大请求数，0 表示不限（环境变量 RATE_LIMIT）")
	flag.StringVar(&C.CORSOrigin, "cors-origin", "*", "允许的 CORS 来源，* 表示全部（环境变量 CORS_ORIGIN）")
	flag.IntVar(&C.LogRetentionDays, "log-retention-days", 30, "日志文件保留天数，0 表示永久保留（环境变量 LOG_RETENTION_DAYS）")
	flag.BoolVar(&C.LogConsole, "log-console", false, "同时将运行日志输出到终端（默认 false，环境变量 LOG_CONSOLE）")
	flag.BoolVar(&C.FnOSApp, "fnos-app", false, "以飞牛 fnOS 统一网关应用模式运行")
	flag.StringVar(&C.GatewaySocket, "gateway-socket", "", "飞牛统一网关 Unix Socket 路径（仅 -fnos-app）")
	flag.StringVar(&C.GatewayWebDir, "gateway-web-dir", "", "飞牛网关前缀版前端目录（默认与 web-dir 相同）")
	flag.StringVar(&C.GatewayPrefix, "gateway-prefix", "/app/techfunway-reminders", "飞牛统一网关路径前缀（仅 -fnos-app）")
	flag.StringVar(&C.DeviceType, "device-type", "", "部署形态标识（fnos/docker，仅用于匿名统计的平台分布，环境变量 DEVICE_TYPE）")
	flag.BoolVar(&C.DisableStats, "disable-stats", false, "禁用匿名使用统计上报（也可设置环境变量 DISABLE_STATS=1）")
	flag.Usage = PrintHelp
	flag.Parse()

	// 记录调用方是否显式指定了 -web-dir / WEB_DIR：只有没指定时才自动探测，
	// 显式指定的一律照用（错也要错得明确，不能悄悄换成别的目录）。
	webDirExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "web-dir" {
			webDirExplicit = true
		}
	})

	// `smallgo help` (positional) or `-help`/`-h` both request help. Help and
	// version are print-and-exit modes, so return early without creating the
	// data directory as a side effect.
	if flag.NArg() > 0 && flag.Arg(0) == "help" {
		C.ShowHelp = true
	}
	if C.ShowHelp || C.ShowVersion {
		return C
	}

	if v := os.Getenv("HOST"); v != "" {
		C.Host = v
	}
	if v := os.Getenv("PORT"); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			C.Port = i
		}
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		C.DataDir = v
	}
	if v := os.Getenv("DB_PATH"); v != "" {
		C.DBPath = v
	}
	if v := os.Getenv("ENV"); v != "" {
		C.LogMode = v
	}
	if v := os.Getenv("RATE_LIMIT"); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			C.RateLimit = i
		}
	}
	if v := os.Getenv("CORS_ORIGIN"); v != "" {
		C.CORSOrigin = v
	}
	if v := os.Getenv("LOG_RETENTION_DAYS"); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			C.LogRetentionDays = i
		}
	}
	if v := os.Getenv("LOG_CONSOLE"); v != "" {
		if enabled, err := strconv.ParseBool(v); err == nil {
			C.LogConsole = enabled
		}
	}
	if v := os.Getenv("DEVICE_TYPE"); v != "" {
		C.DeviceType = v
	}
	if os.Getenv("DISABLE_STATS") == "1" || os.Getenv("DISABLE_STATS") == "true" {
		C.DisableStats = true
	}

	if v := os.Getenv("WEB_DIR"); v != "" {
		C.WebDir = v
		webDirExplicit = true
	}

	// 前端静态目录：默认 "./" 只在「可执行文件旁边就是 index.html」时成立，
	// 而各平台发行压缩包把前端放在 www/ 子目录里（飞牛包是 ui/，Docker 是
	// static/dist/）。原来写死 "./" 的结果是：直接启动一切正常，浏览器打开
	// 却只有 "404 page not found"——用户根本看不出是前端目录没找对
	// （2026-12-02 Windows 用户实测反馈）。
	//
	// 这里在「调用方没显式指定 -web-dir」时按约定顺序探测：当前目录 → ./www
	// → ./ui → ./static/dist，命中第一个含 index.html 的。显式传了 -web-dir
	// 就不猜（传错是调用方的责任，由启动告警明确指出）。
	if !webDirExplicit {
		C.WebDir = resolveWebDir(C.WebDir)
	}
	if C.GatewayWebDir == "" {
		C.GatewayWebDir = C.WebDir
	}

	if C.UploadDir == "" {
		C.UploadDir = filepath.Join(C.DataDir, "uploads")
	}
	if C.DBPath == "" {
		C.DBPath = filepath.Join(C.DataDir, "db", "reminder.db")
	}
	if C.LogDir == "" {
		C.LogDir = filepath.Join(C.DataDir, "logs")
	}

	os.MkdirAll(C.DataDir, 0755)
	os.MkdirAll(filepath.Join(C.DataDir, "db"), 0755)
	os.MkdirAll(filepath.Join(C.DataDir, "logs"), 0755)
	os.MkdirAll(filepath.Join(C.DataDir, "uploads"), 0755)
	os.MkdirAll(C.UploadDir, 0755)

	return C
}

// webDirCandidates 是「调用方没显式指定 -web-dir」时按顺序探测的前端目录。
//
// 与各发行形态一一对应：
//
//	./           源码构建 / make dev（前端就放在可执行文件旁边）
//	./www        各平台二进制压缩包（Windows zip / macOS、Linux tar.gz）
//	./ui         飞牛 fpk（main 脚本已显式传 -web-dir，这里只是兜底）
//	./static/dist Docker 镜像（ENTRYPOINT 已显式传，这里同样只是兜底）
var webDirCandidates = []string{"./", "./www", "./ui", "./static/dist"}

// resolveWebDir 在候选目录里找第一个含 index.html 的；都找不到时原样返回
// 调用方给的值（server 启动时会给出明确告警，而不是静默 404）。
func resolveWebDir(preferred string) string {
	for _, dir := range webDirCandidates {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err == nil {
			return dir
		}
	}
	return preferred
}

// WebDirReady 判断某个前端目录是否真的可用（含 index.html 与 assets/）。
// server 启动时用它决定是否打「前端目录不可用」的告警。
func WebDirReady(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "assets")); err != nil {
		return false
	}
	return true
}

// PrintHelp prints a user-facing guide to the startup parameters. It is wired
// as flag.Usage so it also shows on invalid flags.
func PrintHelp() {
	fmt.Print(`提醒事项 — 简洁可靠的多渠道提醒应用

用法:
  reminder [选项]
  reminder setup|start|stop|restart|status
 reminder help            显示本帮助
  reminder -version        显示版本信息

启动参数:
  -host string
        监听地址：留空=只绑本机回环 127.0.0.1 与局域网 IPv4 地址（不监听 IPv6 全地址）；
        0.0.0.0 = 全部地址（含 IPv6，公网可达）；127.0.0.1 = 仅本机；环境变量 HOST
  -port int
        服务监听端口（默认 8906，环境变量 PORT）
  -data-dir string
        数据目录，存放数据库、上传文件与日志（默认 "./data"，环境变量 DATA_DIR）
  -web-dir string
        前端静态文件目录（默认 "./"）
  -upload-dir string
        上传文件目录（默认 "<data-dir>/uploads"）
  -logmode string
        日志模式：release 或 debug（默认 "release"，环境变量 ENV）
  -rate-limit int
        公开接口每分钟最大请求数，0 表示不限（默认 20，环境变量 RATE_LIMIT）
  -cors-origin string
        允许的 CORS 来源，* 表示全部（默认 "*"，环境变量 CORS_ORIGIN）
  -log-retention-days int
        日志文件保留天数，0 表示永久保留（默认 30，环境变量 LOG_RETENTION_DAYS）
  -log-console
        同时将运行日志输出到终端（默认 false，环境变量 LOG_CONSOLE）
  -fnos-app
        以飞牛 fnOS 统一网关应用模式运行（默认 false）
  -gateway-socket string
        飞牛统一网关 Unix Socket 路径（仅 -fnos-app）
  -gateway-prefix string
        飞牛统一网关路径前缀（默认 "/app/techfunway-reminders"，仅 -fnos-app）
  -device-type string
        部署形态标识（fnos/docker，仅用于匿名统计的平台分布，环境变量 DEVICE_TYPE）
  -disable-stats
        禁用匿名使用统计上报（默认 false，也可设置环境变量 DISABLE_STATS=1）
  -reset-admin-password
        将管理员密码重置为 admin123 后退出
  -version
        显示版本信息后退出
  -help, -h
        显示本帮助

环境变量:
  HOST、PORT、DATA_DIR、DB_PATH、ENV、RATE_LIMIT、CORS_ORIGIN、LOG_RETENTION_DAYS、
  LOG_CONSOLE、DEVICE_TYPE、DISABLE_STATS
  环境变量的优先级高于启动参数。

示例:
  reminder -port 8906 -data-dir /var/lib/reminder
  DATA_DIR=/app/data RATE_LIMIT=0 reminder
`)
}

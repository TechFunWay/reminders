package reminder

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"smallgo/server/response"
	"smallgo/server/sysconfig"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type deliveryError struct {
	Code      string
	Message   string
	Permanent bool
}

func (e *deliveryError) Error() string { return e.Message }

type sendResult struct {
	ExternalID string
}

var cnMobile = regexp.MustCompile(`^1[3-9]\d{9}$`)

func handleChannelStatuses(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		response.Success(c, channelStatuses(db, currentUserID(c)))
	}
}

func handleProviderStatuses(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		response.Success(c, gin.H{
			"email": gin.H{"configured": emailConfigured(db)}, "sms": gin.H{"configured": smsConfigured(db)},
			"feishu": gin.H{"configured": feishuConfigured(db)}, "qq": gin.H{"configured": qqConfigured(db)},
		})
	}
}

// The notification brand is the human-readable source shown in robot
// messages. It is separate from the sender mailbox so a friendly product name
// can be used consistently in Feishu and QQ.
func handleNotificationBrand(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet {
			response.Success(c, gin.H{"name": notificationBrand(db)})
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			response.ErrorBadRequest(c, "通知来源名称无效")
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || len([]rune(in.Name)) > 40 {
			response.ErrorBadRequest(c, "通知来源名称应为 1 到 40 个字符")
			return
		}
		if err := saveProviderSettings(db, "notification_brand", map[string]string{"name": in.Name}); err != nil {
			response.ErrorInternal(c, "保存通知来源名称失败")
			return
		}
		response.Success(c, gin.H{"name": in.Name})
	}
}

func handleSaveProvider(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		provider := strings.ToLower(c.Param("provider"))
		if provider != ChannelEmail && provider != ChannelSMS && provider != ChannelQQ {
			response.ErrorBadRequest(c, "不支持的通知服务")
			return
		}
		var values map[string]string
		if err := c.ShouldBindJSON(&values); err != nil {
			response.ErrorBadRequest(c, "配置参数无效")
			return
		}
		for k, v := range values {
			values[k] = strings.TrimSpace(v)
		}
		valid := false
		switch provider {
		case ChannelEmail:
			host := strings.TrimSpace(strings.ToLower(values["host"]))
			valid = strings.Contains(host, ".") && !strings.ContainsAny(host, " /:@") && values["from_address"] != ""
			if !valid {
				response.ErrorBadRequest(c, "SMTP 服务器应填写完整域名，例如 smtp.qq.com，而不是 SMTP")
				return
			}
		case ChannelSMS:
			valid = values["webhook_url"] != ""
		case ChannelQQ:
			valid = values["app_id"] != "" && values["app_secret"] != ""
			if link := values["bot_link"]; link != "" {
				parsed, err := url.ParseRequestURI(link)
				if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
					response.ErrorBadRequest(c, "机器人主页应填写有效的 http 或 https 链接")
					return
				}
			}
		}
		if !valid {
			response.ErrorBadRequest(c, "请填写必填配置")
			return
		}
		if err := saveProviderSettings(db, provider, values); err != nil {
			response.ErrorInternal(c, "保存通知服务配置失败")
			return
		}
		response.Success(c, gin.H{"configured": true})
	}
}

func handleSaveFeishuProvider(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			AppID     string `json:"app_id"`
			AppSecret string `json:"app_secret"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			response.ErrorBadRequest(c, "配置参数无效")
			return
		}
		in.AppID, in.AppSecret = strings.TrimSpace(in.AppID), strings.TrimSpace(in.AppSecret)
		if in.AppID == "" || in.AppSecret == "" {
			response.ErrorBadRequest(c, "请填写 App ID 和 App Secret")
			return
		}
		secret, err := encryptTarget(db, in.AppID+"\n"+in.AppSecret)
		if err != nil {
			response.ErrorInternal(c, "加密飞书配置失败")
			return
		}
		row := ProviderConfig{Provider: ChannelFeishu, Secret: secret}
		if err := db.Where("provider = ?", ChannelFeishu).Assign(map[string]interface{}{"secret": secret}).FirstOrCreate(&row).Error; err != nil {
			response.ErrorInternal(c, "保存飞书配置失败")
			return
		}
		response.Success(c, gin.H{"configured": true})
	}
}

func handleBindChannel(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		channel := strings.ToLower(c.Param("channel"))
		if channel == ChannelInApp || !supportedChannels[channel] {
			response.ErrorBadRequest(c, "该渠道不支持绑定")
			return
		}
		var in struct {
			Target string `json:"target"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			response.ErrorBadRequest(c, "绑定参数无效")
			return
		}
		target, err := normalizeTarget(channel, in.Target)
		if err == nil && channel == ChannelFeishu {
			target, err = resolveFeishuOpenID(c.Request.Context(), db, target)
		}
		if err != nil {
			response.ErrorBadRequest(c, err.Error())
			return
		}
		// Email allows several receiving mailboxes per user; every other
		// channel keeps the single-binding replace semantics below.
		if channel == ChannelEmail {
			duplicate, err := emailTargetExists(db, currentUserID(c), target)
			if err != nil {
				response.ErrorInternal(c, "读取已有绑定失败")
				return
			}
			if duplicate {
				response.ErrorBadRequest(c, "该邮箱已绑定过")
				return
			}
		}
		encrypted, err := encryptTarget(db, target)
		if err != nil {
			response.ErrorInternal(c, "加密绑定信息失败")
			return
		}
		now := time.Now()
		binding := ChannelBinding{
			UserID: currentUserID(c), Channel: channel, Target: encrypted,
			TargetMasked: maskTarget(channel, target), Status: "active", VerifiedAt: &now,
		}
		var saveErr error
		if channel == ChannelEmail {
			saveErr = db.Create(&binding).Error
		} else {
			saveErr = db.Where("user_id = ? AND channel = ?", binding.UserID, channel).
				Assign(map[string]interface{}{
					"target": encrypted, "target_masked": binding.TargetMasked,
					"status": "active", "verified_at": &now, "last_error_code": "",
				}).FirstOrCreate(&binding).Error
		}
		if saveErr != nil {
			response.ErrorInternal(c, "保存绑定失败")
			return
		}
		publishDataChanged(binding.UserID, "channel", "bound", binding.ID, originClientID(c))
		response.Success(c, binding)
	}
}

// emailTargetExists compares the plaintext of existing email bindings, since
// the encrypted target is randomised and cannot be de-duplicated in SQL.
func emailTargetExists(db *gorm.DB, userID uint, target string) (bool, error) {
	var bindings []ChannelBinding
	if err := db.Where("user_id = ? AND channel = ?", userID, ChannelEmail).Find(&bindings).Error; err != nil {
		return false, err
	}
	for _, binding := range bindings {
		plain, err := decryptTarget(db, binding.Target)
		if err != nil {
			continue
		}
		if strings.EqualFold(plain, target) {
			return true, nil
		}
	}
	return false, nil
}

func handleDeleteChannelBinding(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		channel := strings.ToLower(c.Param("channel"))
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil || channel == ChannelInApp || !supportedChannels[channel] {
			response.ErrorBadRequest(c, "绑定记录无效")
			return
		}
		result := db.Where("id = ? AND user_id = ? AND channel = ?", id, currentUserID(c), channel).Delete(&ChannelBinding{})
		if result.Error != nil {
			response.ErrorInternal(c, "删除绑定失败")
			return
		}
		if result.RowsAffected == 0 {
			response.ErrorBadRequest(c, "绑定记录不存在")
			return
		}
		publishDataChanged(currentUserID(c), "channel", "binding-deleted", uint(id), originClientID(c))
		response.Success(c, gin.H{"deleted": true})
	}
}

func handleToggleChannel(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		channel := strings.ToLower(c.Param("channel"))
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			response.ErrorBadRequest(c, "渠道参数无效")
			return
		}
		status := "disabled"
		if in.Enabled {
			status = "active"
		}
		result := db.Model(&ChannelBinding{}).Where("user_id = ? AND channel = ?", currentUserID(c), channel).Update("status", status)
		if result.Error != nil {
			response.ErrorInternal(c, "更新渠道失败")
			return
		}
		if result.RowsAffected == 0 {
			response.ErrorBadRequest(c, "请先绑定该渠道")
			return
		}
		publishDataChanged(currentUserID(c), "channel", "toggled", 0, originClientID(c))
		response.Success(c, gin.H{"status": status})
	}
}

func handleUnbindChannel(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		channel := strings.ToLower(c.Param("channel"))
		if err := db.Where("user_id = ? AND channel = ?", currentUserID(c), channel).Delete(&ChannelBinding{}).Error; err != nil {
			response.ErrorInternal(c, "解绑失败")
			return
		}
		publishDataChanged(currentUserID(c), "channel", "unbound", 0, originClientID(c))
		response.Success(c, gin.H{"deleted": true})
	}
}

func handleTestChannel(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		channel := strings.ToLower(c.Param("channel"))
		if !supportedChannels[channel] {
			response.ErrorBadRequest(c, "不支持的通知渠道")
			return
		}
		userID := currentUserID(c)
		item := Reminder{ID: 0, UserID: userID, Title: "这是一条测试提醒", Notes: "渠道已经连接成功。"}
		result, err := sendChannel(c.Request.Context(), db, channel, userID, item, "test-"+strconv.FormatInt(time.Now().UnixNano(), 10), nil)
		if err != nil {
			response.ErrorBadRequest(c, err.Error())
			return
		}
		now := time.Now()
		_ = db.Model(&ChannelBinding{}).Where("user_id = ? AND channel = ?", userID, channel).Updates(map[string]interface{}{
			"last_tested_at": &now, "last_error_code": "",
		}).Error
		response.Success(c, gin.H{"sent": true, "external_id": result.ExternalID})
	}
}

func handleCreateQQBindCode(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !qqConfigured(db) {
			response.ErrorBadRequest(c, "QQ 机器人尚未开通")
			return
		}
		_ = db.Where("user_id = ?", currentUserID(c)).Delete(&QQBindCode{}).Error
		code, err := newQQBindCode()
		if err != nil {
			response.ErrorInternal(c, "生成绑定码失败")
			return
		}
		row := QQBindCode{UserID: currentUserID(c), Code: code, ExpiresAt: time.Now().Add(10 * time.Minute)}
		if err := db.Create(&row).Error; err != nil {
			response.ErrorInternal(c, "保存绑定码失败")
			return
		}
		response.Success(c, gin.H{"code": code, "expires_at": row.ExpiresAt})
	}
}

func channelStatuses(db *gorm.DB, userID uint) []ChannelStatus {
	var bindings []ChannelBinding
	_ = db.Where("user_id = ?", userID).Find(&bindings).Error
	byChannel := map[string][]ChannelBinding{}
	for _, binding := range bindings {
		byChannel[binding.Channel] = append(byChannel[binding.Channel], binding)
	}
	defs := []ChannelStatus{
		{Channel: ChannelInApp, Label: "站内消息", Configured: true, Bound: true, Status: "active", Description: "在通知中心准时提醒"},
		{Channel: ChannelEmail, Label: "电子邮件", Configured: emailConfigured(db), Description: "适合重要事项和较长内容，可绑定多个接收邮箱"},
		{Channel: ChannelSMS, Label: "手机短信", Configured: smsConfigured(db), Description: "无需打开应用即可收到"},
		{Channel: ChannelFeishu, Label: "飞书机器人", Configured: feishuConfigured(db), Description: "由企业自建应用机器人单聊提醒"},
		{Channel: ChannelQQ, Label: "QQ 机器人", Configured: qqConfigured(db), Description: "通过 QQ 机器人主动单聊提醒"},
		{Channel: ChannelDingTalk, Label: "钉钉群机器人", Configured: true, Description: "个人群自定义机器人，无需创建钉钉应用"},
		{Channel: ChannelWeChat, Label: "微信通知（企业微信机器人）", Configured: true, Description: "群机器人 Webhook，消息可同步到微信"},
		{Channel: ChannelBark, Label: "Bark 推送（iOS）", Configured: true, Description: "Bark App 手机推送，适合 iPhone / iPad，支持官方服务与自部署 bark-server"},
	}
	for i := range defs {
		if defs[i].Channel == ChannelQQ {
			// This is intentionally public metadata: it lets a new user open the
			// already-configured QQ bot before sending the one-time bind code.
			if settings, err := providerSettings(db, ChannelQQ); err == nil {
				defs[i].BotLink = settings["bot_link"]
			}
		}
		list := byChannel[defs[i].Channel]
		if len(list) == 0 {
			if defs[i].Channel != ChannelInApp {
				defs[i].Status = "unbound"
			}
			continue
		}
		defs[i].Bound = true
		defs[i].Status, defs[i].TargetMasked = list[0].Status, list[0].TargetMasked
		for _, binding := range list {
			if binding.Status == "active" {
				defs[i].Status, defs[i].TargetMasked = binding.Status, binding.TargetMasked
				break
			}
		}
		// Only email surfaces each target individually so the UI can add or
		// remove addresses one by one.
		if defs[i].Channel == ChannelEmail {
			for _, binding := range list {
				defs[i].Bindings = append(defs[i].Bindings, ChannelBindingItem{
					ID: binding.ID, TargetMasked: binding.TargetMasked, Status: binding.Status,
				})
			}
		}
	}
	return defs
}

func normalizeTarget(channel, raw string) (string, error) {
	target := strings.TrimSpace(raw)
	switch channel {
	case ChannelEmail:
		addr, err := mail.ParseAddress(target)
		if err != nil || addr.Address != target {
			return "", errors.New("请输入有效的邮箱地址")
		}
	case ChannelSMS:
		target = strings.TrimPrefix(target, "+86")
		if !cnMobile.MatchString(target) {
			return "", errors.New("请输入有效的中国大陆手机号")
		}
	case ChannelFeishu:
		if target == "" || len(target) > 200 {
			return "", errors.New("请输入飞书工作邮箱、中国大陆手机号或 OpenID")
		}
	case ChannelQQ:
		if target == "" || len(target) > 200 {
			return "", errors.New("请输入有效的平台 OpenID")
		}
	case ChannelDingTalk:
		return normalizeDingTalkWebhook(target)
	case ChannelWeChat:
		return normalizeWeChatWebhook(target)
	case ChannelBark:
		return normalizeBarkTarget(target)
	default:
		return "", errors.New("不支持的通知渠道")
	}
	return target, nil
}

func maskTarget(channel, target string) string {
	switch channel {
	case ChannelEmail:
		parts := strings.Split(target, "@")
		if len(parts) == 2 {
			name := parts[0]
			if len(name) > 2 {
				name = name[:2] + "***"
			} else {
				name += "***"
			}
			return name + "@" + parts[1]
		}
	case ChannelSMS:
		if len(target) == 11 {
			return target[:3] + "****" + target[7:]
		}
	case ChannelDingTalk:
		return "钉钉机器人 Webhook（已加密）"
	case ChannelWeChat:
		return "企业微信群机器人 Webhook（已加密）"
	case ChannelBark:
		return "Bark 设备密钥（已加密）"
	default:
		if len(target) > 10 {
			return target[:5] + "…" + target[len(target)-4:]
		}
	}
	return target
}

// normalizeDingTalkWebhook only accepts the official custom-robot endpoint.
// A user-provided webhook is an outbound-request capability, so accepting an
// arbitrary URL here would turn a personal channel binding into an SSRF sink.
func normalizeDingTalkWebhook(raw string) (string, error) {
	endpoint, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(endpoint.Scheme, "https") ||
		!strings.EqualFold(endpoint.Hostname(), "oapi.dingtalk.com") || endpoint.Port() != "" ||
		endpoint.User != nil || endpoint.Path != "/robot/send" || endpoint.Fragment != "" {
		return "", errors.New("请输入有效的钉钉自定义机器人 Webhook 地址")
	}
	query := endpoint.Query()
	tokens, ok := query["access_token"]
	if !ok || len(query) != 1 || len(tokens) != 1 || strings.TrimSpace(tokens[0]) == "" || len(tokens[0]) > 500 {
		return "", errors.New("请粘贴仅含 access_token 的钉钉机器人 Webhook 地址")
	}
	endpoint.Scheme = "https"
	endpoint.Host = "oapi.dingtalk.com"
	endpoint.RawQuery = url.Values{"access_token": []string{tokens[0]}}.Encode()
	return endpoint.String(), nil
}

// normalizeWeChatWebhook only accepts the official WeChat Work (企业微信) group
// robot endpoint. Like the DingTalk channel, a user-supplied webhook is an
// outbound-request capability, so an arbitrary URL would turn a personal
// binding into an SSRF sink; the host and path are pinned and the key is
// rebuilt from the single "key" query parameter.
//
// 为什么不直接支持个人微信：个人微信没有官方入站 webhook。企业微信群里添加
// "群机器人" 后，把机器人推到微信（企业微信的「微信插件」），手机微信即可收到
// 推送——这是大陆用户说「微信 webhook」时唯一官方且可靠的路径。
func normalizeWeChatWebhook(raw string) (string, error) {
	endpoint, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(endpoint.Scheme, "https") ||
		!strings.EqualFold(endpoint.Hostname(), "qyapi.weixin.qq.com") || endpoint.Port() != "" ||
		endpoint.User != nil || endpoint.Path != "/cgi-bin/webhook/send" || endpoint.Fragment != "" {
		return "", errors.New("请输入有效的企业微信群机器人 Webhook 地址（https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…）")
	}
	query := endpoint.Query()
	keys, ok := query["key"]
	if !ok || len(query) != 1 || len(keys) != 1 || strings.TrimSpace(keys[0]) == "" || len(keys[0]) > 200 {
		return "", errors.New("请粘贴仅含 key 的企业微信群机器人 Webhook 地址")
	}
	endpoint.Scheme = "https"
	endpoint.Host = "qyapi.weixin.qq.com"
	endpoint.RawQuery = url.Values{"key": []string{keys[0]}}.Encode()
	return endpoint.String(), nil
}

var barkKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{4,128}$`)

// barkMetadataHosts 封掉云厂商元数据地址。自部署 Bark 需要允许用户填写自己的
// 服务器（常见于家里的 NAS 或局域网 http 地址），但不能让渠道绑定变成读取
// 云主机元数据的入口。
var barkMetadataHosts = map[string]bool{
	"169.254.169.254":          true,
	"100.100.100.200":          true,
	"metadata.google.internal": true,
	"metadata":                 true,
	"fd00:ec2::254":            true,
}

// barkHostBlocked 拒绝云元数据主机、链路本地地址（169.254.0.0/16、fe80::/10）、
// 未指定地址与组播地址。家里的 NAS / 局域网私有地址（192.168/10/172.16、127.0.0.1）
// 仍然放行，自部署 bark-server 常见于这些位置。
func barkHostBlocked(hostname string) bool {
	if hostname == "" || barkMetadataHosts[hostname] {
		return true
	}
	ip := net.ParseIP(hostname)
	if ip == nil {
		return false
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast()
}

// normalizeBarkTarget accepts:
//   - a bare device key -> the official https://api.day.app/<key>
//   - the full push address shown in the Bark App, either the official server
//     (https://api.day.app/<key>) or a self-hosted bark-server
//     (https://bark.example.com/<key>, http://nas.local:8080/bark/<key>)
//
// 自部署 Bark 是粉丝明确提的场景，所以允许自定义主机（包括局域网 http）；
// 仍然要求 http/https、拒绝 userinfo / 查询串 / 锚点，把最后一段路径固定为
// 设备密钥，并拦截云元数据地址，避免变成任意出站能力。
func normalizeBarkTarget(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "http://") && !strings.HasPrefix(strings.ToLower(value), "https://") {
		if !barkKeyPattern.MatchString(value) {
			return "", errors.New("请输入有效的 Bark 设备密钥（在 Bark App 首页复制）")
		}
		return "https://api.day.app/" + value, nil
	}
	base, key, err := barkBaseAndKey(value)
	if err != nil {
		return "", err
	}
	return base + "/" + key, nil
}

// barkBaseAndKey splits a Bark push address into the server base
// (scheme://host[:port][/prefix]) and the device key (last path segment).
func barkBaseAndKey(raw string) (string, string, error) {
	endpoint, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return "", "", errors.New("请输入 Bark App 里的推送地址（如 https://api.day.app/xxxxxxxx 或 https://你的域名/xxxxxxxx）")
	}
	hostname := strings.ToLower(strings.TrimSuffix(endpoint.Hostname(), "."))
	if barkHostBlocked(hostname) {
		return "", "", errors.New("不支持该 Bark 服务器地址")
	}
	segments := make([]string, 0, 4)
	for _, seg := range strings.Split(strings.Trim(endpoint.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", "", errors.New("Bark 推送地址无效")
		}
		segments = append(segments, seg)
	}
	if len(segments) == 0 {
		return "", "", errors.New("Bark 推送地址里缺少设备密钥")
	}
	// 官方 Bark 首页复制出来的地址可能连带「标题 / 正文」示例段
	// （https://api.day.app/<key>/标题/内容），密钥固定在第一段；
	// 自部署地址通常只有「[路径前缀]/<key>」，密钥取最后一段。
	var key string
	if hostname == "api.day.app" {
		key = segments[0]
		segments = segments[:1]
	} else {
		key = segments[len(segments)-1]
	}
	if !barkKeyPattern.MatchString(key) {
		return "", "", errors.New("请输入有效的 Bark 设备密钥（在 Bark App 首页复制）")
	}
	host := hostname
	if port := endpoint.Port(); port != "" {
		host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}
	canonical := (&url.URL{Scheme: endpoint.Scheme, Host: host, Path: "/" + strings.Join(segments, "/")}).String()
	return strings.TrimSuffix(canonical, "/"+key), key, nil
}

// sendBark posts a push request to the Bark server configured in the target
// (official api.day.app or a self-hosted bark-server). Title carries the brand
// prefix; body is the same channel-rendered text used by other bots.
func sendBark(ctx context.Context, db *gorm.DB, target string, item Reminder) (sendResult, error) {
	base, key, err := barkBaseAndKey(target)
	if err != nil || key == "" {
		return sendResult{}, &deliveryError{Code: "BARK_SEND_FAILED", Message: "Bark 推送地址无效，请重新绑定", Permanent: true}
	}
	title := "【" + notificationBrand(db) + "】提醒"
	body := limitRobotMessage("⏰ "+item.Title+"\n", item, ChannelBark)
	var result struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	payload := map[string]interface{}{
		"device_key": key,
		"title":      title,
		"body":       body,
		"group":      notificationBrand(db),
	}
	if err := postJSON(ctx, base+"/push", "", payload, &result); err != nil {
		return sendResult{}, doNotRetryExternalSend(err)
	}
	if result.Code == nil || *result.Code != 200 {
		code := "未知"
		if result.Code != nil {
			code = strconv.Itoa(*result.Code)
		}
		msg := strings.TrimSpace(result.Message)
		if msg == "" {
			msg = "未知错误"
		}
		return sendResult{}, &deliveryError{Code: "BARK_SEND_FAILED", Message: "Bark 推送失败：" + msg + "（状态码：" + code + "）", Permanent: true}
	}
	// Bark 不回传消息 ID；不能把设备密钥当作 external_message_id 落库或回给前端，
	// 否则「密钥仅加密保存、不在页面/日志出现」的承诺会被投递记录打破。
	return sendResult{}, nil
}

func encryptionKey(db *gorm.DB) ([]byte, error) {
	if raw := os.Getenv("REMINDER_DATA_KEY"); raw != "" {
		sum := sha256.Sum256([]byte(raw))
		return sum[:], nil
	}
	secret, err := sysconfig.GetConfig(db, "jwt_secret", 0)
	if err != nil || secret == "" {
		return nil, errors.New("missing encryption key")
	}
	sum := sha256.Sum256([]byte("reminder-channel:" + secret))
	return sum[:], nil
}

func encryptTarget(db *gorm.DB, plain string) (string, error) {
	key, err := encryptionKey(db)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

func decryptTarget(db *gorm.DB, encoded string) (string, error) {
	key, err := encryptionKey(db)
	if err != nil {
		return "", err
	}
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("invalid encrypted target")
	}
	return stringValue(gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil))
}

func stringValue(value []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return string(value), nil
}

// sendChannel delivers one reminder occurrence on one channel. targetIDs
// narrows multi-target channels (email) to specific bindings; nil or empty
// delivers to every active binding.
func sendChannel(ctx context.Context, db *gorm.DB, channel string, userID uint, item Reminder, idempotencyKey string, targetIDs []uint) (sendResult, error) {
	if channel == ChannelInApp {
		n := Notification{UserID: userID, Type: "reminder_due", Title: item.Title, Body: renderNotificationForChannel(item, ChannelInApp)}
		if item.ID > 0 {
			n.ReminderID = &item.ID
		}
		if item.JobID > 0 {
			n.DeliveryJobID = &item.JobID
		}
		var err error
		if item.JobID > 0 {
			result := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "delivery_job_id"}}, DoNothing: true}).Create(&n)
			err = result.Error
			if err == nil && result.RowsAffected == 0 {
				var existing Notification
				if findErr := db.Where("delivery_job_id = ?", item.JobID).First(&existing).Error; findErr == nil {
					return sendResult{ExternalID: strconv.FormatUint(uint64(existing.ID), 10)}, nil
				}
			}
		} else {
			err = db.Create(&n).Error
		}
		if err != nil {
			return sendResult{}, &deliveryError{Code: "INAPP_WRITE_FAILED", Message: "写入站内通知失败"}
		}
		publishNotification(n)
		return sendResult{ExternalID: strconv.FormatUint(uint64(n.ID), 10)}, nil
	}
	// Email resolves its (possibly multiple) recipients inside the switch;
	// every other channel still delivers to exactly one bound target.
	var target string
	if channel != ChannelEmail {
		var binding ChannelBinding
		if err := db.Where("user_id = ? AND channel = ? AND status = ?", userID, channel, "active").First(&binding).Error; err != nil {
			return sendResult{}, &deliveryError{Code: "CHANNEL_NOT_BOUND", Message: "该通知渠道尚未绑定或已停用", Permanent: true}
		}
		decrypted, err := decryptTarget(db, binding.Target)
		if err != nil {
			return sendResult{}, &deliveryError{Code: "TARGET_DECRYPT_FAILED", Message: "读取渠道绑定信息失败", Permanent: true}
		}
		target = decrypted
	}
	switch channel {
	case ChannelEmail:
		recipients, err := activeEmailRecipients(db, userID, targetIDs)
		if err != nil {
			var classified *deliveryError
			if errors.As(err, &classified) {
				return sendResult{}, classified
			}
			return sendResult{}, &deliveryError{Code: "TARGET_DECRYPT_FAILED", Message: "读取渠道绑定信息失败", Permanent: true}
		}
		if len(recipients) == 0 {
			return sendResult{}, &deliveryError{Code: "CHANNEL_NOT_BOUND", Message: "该通知渠道尚未绑定或已停用", Permanent: true}
		}
		return sendEmail(ctx, db, recipients, item)
	case ChannelSMS:
		return sendSMSWebhook(ctx, db, target, item, idempotencyKey)
	case ChannelFeishu:
		return sendFeishu(ctx, db, target, item, idempotencyKey)
	case ChannelQQ:
		return sendQQ(ctx, db, target, item, idempotencyKey)
	case ChannelDingTalk:
		return sendDingTalk(ctx, db, target, item)
	case ChannelWeChat:
		return sendWeChat(ctx, db, target, item)
	case ChannelBark:
		return sendBark(ctx, db, target, item)
	default:
		return sendResult{}, &deliveryError{Code: "CHANNEL_UNSUPPORTED", Message: "不支持的通知渠道", Permanent: true}
	}
}

func notificationBody(item Reminder) string {
	body := ""
	switch {
	case item.DueAt != nil:
		body = "计划时间：" + item.DueAt.In(shanghai()).Format("01月02日 15:04")
	case item.DailyNotifyTime != "":
		// 无日期的每日提醒要说清是「每天几点」，否则用户收到通知还得回列表确认。
		body = "每日通知 · 每天 " + item.DailyNotifyTime
	default:
		body = "你有一条新的提醒"
	}
	// 限次循环带上进度，通知里就能看出这是第几次、还剩几次。
	if item.RepeatCount > 0 {
		done := item.RepeatDone + 1
		if done > item.RepeatCount {
			done = item.RepeatCount
		}
		body += fmt.Sprintf("（第 %d/%d 次）", done, item.RepeatCount)
	}
	return body
}

func emailConfigured(db *gorm.DB) bool {
	values, err := providerSettings(db, ChannelEmail)
	return err == nil && values["host"] != "" && values["from_address"] != ""
}
func smsConfigured(db *gorm.DB) bool {
	values, err := providerSettings(db, ChannelSMS)
	return err == nil && values["webhook_url"] != ""
}
func feishuConfigured(db *gorm.DB) bool {
	_, _, err := feishuCredentials(db)
	return err == nil
}
func qqConfigured(db *gorm.DB) bool {
	values, err := providerSettings(db, ChannelQQ)
	return err == nil && values["app_id"] != "" && values["app_secret"] != ""
}

// activeEmailRecipients decrypts the active email bindings this send should
// reach. 显式选择的邮箱失效时必须 fail closed，绝不能扩大收件人范围。
func activeEmailRecipients(db *gorm.DB, userID uint, targetIDs []uint) ([]string, error) {
	bindings, err := activeEmailBindings(db, userID, targetIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 && len(targetIDs) > 0 {
		return nil, &deliveryError{Code: "CHANNEL_NOT_BOUND", Message: "所选邮件地址已失效，请重新选择通知邮箱", Permanent: true}
	}
	recipients := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		target, err := decryptTarget(db, binding.Target)
		if err != nil {
			return nil, err
		}
		recipients = append(recipients, target)
	}
	return recipients, nil
}

func activeEmailBindings(db *gorm.DB, userID uint, targetIDs []uint) ([]ChannelBinding, error) {
	var bindings []ChannelBinding
	q := db.Where("user_id = ? AND channel = ? AND status = ?", userID, ChannelEmail, "active")
	if len(targetIDs) > 0 {
		q = q.Where("id IN ?", targetIDs)
	}
	err := q.Find(&bindings).Error
	return bindings, err
}

func sendEmail(ctx context.Context, db *gorm.DB, recipients []string, item Reminder) (sendResult, error) {
	values, err := providerSettings(db, ChannelEmail)
	if err != nil || values["host"] == "" || values["from_address"] == "" {
		return sendResult{}, &deliveryError{Code: "PROVIDER_CONFIG_INVALID", Message: "邮件服务尚未配置", Permanent: true}
	}
	host := values["host"]
	port := values["port"]
	if port == "" {
		port = "587"
	}
	from := values["from_address"]
	name := values["from_name"]
	if name == "" {
		name = "提醒事项"
	}
	subject := "提醒：" + item.Title
	body := renderFinalChannelBody(item, ChannelEmail)
	message := []byte("From: " + name + " <" + from + ">\r\n" +
		"To: " + strings.Join(recipients, ", ") + "\r\n" +
		"Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(subject)) + "?=\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body)
	var auth smtp.Auth
	if user := values["username"]; user != "" {
		auth = smtp.PlainAuth("", user, values["password"], host)
	}
	if err := sendSMTP(ctx, host, port, auth, from, recipients, message); err != nil {
		return sendResult{}, &deliveryError{Code: "SMTP_SEND_FAILED", Message: smtpErrorMessage(host, err)}
	}
	return sendResult{}, nil
}

func smtpErrorMessage(host string, err error) string {
	detail := strings.ToLower(err.Error())
	if strings.Contains(detail, "535") || strings.Contains(detail, "authentication failed") || strings.Contains(detail, "login fail") {
		if strings.EqualFold(host, "smtp.qq.com") {
			return "QQ 邮箱 SMTP 登录失败：请先在 QQ 邮箱“设置 → 账号”中开启 POP3/SMTP 或 IMAP/SMTP 服务，用户名填写完整邮箱，并使用新生成的授权码（不是 QQ/邮箱登录密码）"
		}
		return "SMTP 登录失败：请检查用户名，并使用邮件服务商提供的 SMTP 授权码或应用专用密码"
	}
	return "邮件发送失败：" + safeError(err)
}

// Most Chinese mailbox providers use either STARTTLS on 587 or implicit TLS
// on 465. Dial/read/write all honour the caller deadline so a stuck SMTP server
// cannot block the dispatcher forever.
func sendSMTP(ctx context.Context, host, port string, auth smtp.Auth, from string, recipients []string, message []byte) error {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if port == "465" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = tlsConn
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Quit()
	if port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return err
			}
		}
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return err
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(message); err != nil {
		_ = writer.Close()
		return err
	}
	return writer.Close()
}

func sendSMSWebhook(ctx context.Context, db *gorm.DB, target string, item Reminder, key string) (sendResult, error) {
	values, _ := providerSettings(db, ChannelSMS)
	endpoint := values["webhook_url"]
	if endpoint == "" {
		return sendResult{}, &deliveryError{Code: "PROVIDER_CONFIG_INVALID", Message: "短信服务尚未配置", Permanent: true}
	}
	payload := map[string]interface{}{
		"phone": target, "title": truncateRunes(item.Title, 32),
		"due_at": item.DueAt, "idempotency_key": key,
		// 新增字段向后兼容：旧 webhook 忽略未知字段，新 webhook 可直接展示模板正文。
		"body":        renderNotificationForChannel(item, ChannelSMS),
		"template_id": effectiveTemplateID(item.TemplateID, ChannelSMS),
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := postJSON(ctx, endpoint, values["webhook_token"], payload, &out); err != nil {
		return sendResult{}, err
	}
	return sendResult{ExternalID: out.ID}, nil
}

// sendDingTalk delivers to a user-owned custom group robot. The user creates
// that robot in DingTalk and pastes only its official webhook; no app ID,
// OAuth callback, or organisation-wide administrator configuration is needed.
func sendDingTalk(ctx context.Context, db *gorm.DB, webhook string, item Reminder) (sendResult, error) {
	var result struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := postJSON(ctx, webhook, "", map[string]interface{}{
		"msgtype": "text",
		"text":    map[string]string{"content": dingTalkNotificationText(db, item)},
	}, &result); err != nil {
		return sendResult{}, doNotRetryExternalSend(err)
	}
	if result.ErrCode == nil || *result.ErrCode != 0 {
		code := "未知"
		if result.ErrCode != nil {
			code = strconv.Itoa(*result.ErrCode)
		}
		return sendResult{}, &deliveryError{
			Code:      "DINGTALK_SEND_FAILED",
			Message:   "钉钉机器人拒绝了消息，请检查机器人仍在群内、Webhook 是否完整，并确认安全关键词为“提醒”（错误码：" + code + "）",
			Permanent: true,
		}
	}
	return sendResult{}, nil
}

// sendWeChat delivers to a WeChat Work (企业微信) group robot. The robot's
// text message is plain text and is the most compatible msgtype across the
// WeChat Work client and the WeChat plugin, so no markdown is used. Errors are
// reported with the robot's own errcode so the user can fix the usual causes:
// the robot was removed from the group, or the key was rotated.
func sendWeChat(ctx context.Context, db *gorm.DB, webhook string, item Reminder) (sendResult, error) {
	var result struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := postJSON(ctx, webhook, "", map[string]interface{}{
		"msgtype": "text",
		"text":    map[string]string{"content": weChatNotificationText(db, item)},
	}, &result); err != nil {
		return sendResult{}, doNotRetryExternalSend(err)
	}
	if result.ErrCode == nil || *result.ErrCode != 0 {
		code := "未知"
		if result.ErrCode != nil {
			code = strconv.Itoa(*result.ErrCode)
		}
		return sendResult{}, &deliveryError{
			Code:      "WECHAT_SEND_FAILED",
			Message:   "企业微信群机器人拒绝了消息，请确认机器人仍在群内、Webhook 的 key 未被重置（错误码：" + code + "）",
			Permanent: true,
		}
	}
	return sendResult{}, nil
}

func sendFeishu(ctx context.Context, db *gorm.DB, openID string, item Reminder, idempotencyKey string) (sendResult, error) {
	base, token, err := feishuTenantAccessToken(ctx, db)
	if err != nil {
		return sendResult{}, err
	}
	content, _ := json.Marshal(map[string]string{"text": robotNotificationText(db, item)})
	var sendResp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	// Feishu uses uuid to de-duplicate a repeated submission of one message;
	// its API limits this field to 50 characters.
	if len(idempotencyKey) > 50 {
		idempotencyKey = idempotencyKey[:50]
	}
	endpoint := base + "/open-apis/im/v1/messages?receive_id_type=open_id&uuid=" + url.QueryEscape(idempotencyKey)
	if err := postJSON(ctx, endpoint, "Bearer "+token, map[string]interface{}{
		"receive_id": openID, "msg_type": "text", "content": string(content),
	}, &sendResp); err != nil {
		return sendResult{}, doNotRetryExternalSend(err)
	}
	if sendResp.Code != 0 {
		permanent := sendResp.Code >= 230000 && sendResp.Code < 240000
		return sendResult{}, &deliveryError{Code: "FEISHU_SEND_FAILED", Message: "飞书发送失败：" + sendResp.Msg, Permanent: permanent}
	}
	return sendResult{ExternalID: sendResp.Data.MessageID}, nil
}

func resolveFeishuOpenID(ctx context.Context, db *gorm.DB, identifier string) (string, error) {
	identifier = strings.TrimSpace(identifier)
	if strings.HasPrefix(identifier, "ou_") {
		return identifier, nil
	}

	var emails, mobiles []string
	if addr, err := mail.ParseAddress(identifier); err == nil && addr.Address == identifier {
		emails = []string{identifier}
	} else {
		mobile := strings.TrimPrefix(identifier, "+86")
		if !cnMobile.MatchString(mobile) {
			return "", errors.New("请输入飞书工作邮箱、中国大陆手机号或 OpenID")
		}
		mobiles = []string{mobile}
	}

	base, token, err := feishuTenantAccessToken(ctx, db)
	if err != nil {
		return "", err
	}
	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			UserList []struct {
				UserID string `json:"user_id"`
			} `json:"user_list"`
		} `json:"data"`
	}
	endpoint := base + "/open-apis/contact/v3/users/batch_get_id?user_id_type=open_id"
	if err := postJSON(ctx, endpoint, "Bearer "+token, map[string]interface{}{"emails": emails, "mobiles": mobiles}, &result); err != nil {
		return "", err
	}
	if result.Code != 0 {
		return "", &deliveryError{Code: "FEISHU_USER_LOOKUP_FAILED", Message: "无法查询飞书用户：" + result.Msg, Permanent: true}
	}
	if len(result.Data.UserList) != 1 || !strings.HasPrefix(result.Data.UserList[0].UserID, "ou_") {
		return "", &deliveryError{Code: "FEISHU_USER_NOT_FOUND", Message: "未找到该飞书用户，请确认应用可见范围和通讯录权限", Permanent: true}
	}
	return result.Data.UserList[0].UserID, nil
}

func feishuTenantAccessToken(ctx context.Context, db *gorm.DB) (string, string, error) {
	appID, appSecret, err := feishuCredentials(db)
	if err != nil {
		return "", "", &deliveryError{Code: "PROVIDER_CONFIG_INVALID", Message: "飞书服务尚未由管理员开通", Permanent: true}
	}
	base := strings.TrimRight(os.Getenv("FEISHU_BASE_URL"), "/")
	if base == "" {
		base = "https://open.feishu.cn"
	}
	var tokenResp struct {
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
	}
	if err := postJSON(ctx, base+"/open-apis/auth/v3/tenant_access_token/internal", "", map[string]string{
		"app_id": appID, "app_secret": appSecret,
	}, &tokenResp); err != nil {
		return "", "", err
	}
	if tokenResp.Code != 0 || tokenResp.TenantAccessToken == "" {
		return "", "", &deliveryError{Code: "FEISHU_TOKEN_FAILED", Message: "获取飞书访问凭证失败：" + tokenResp.Msg}
	}
	return base, tokenResp.TenantAccessToken, nil
}

// Database settings take priority so an administrator can finish setup from
// the app. Environment variables remain a backwards-compatible deployment
// option for automated installations.
func feishuCredentials(db *gorm.DB) (string, string, error) {
	var row ProviderConfig
	if db != nil {
		if err := db.Where("provider = ?", ChannelFeishu).First(&row).Error; err == nil {
			plain, decErr := decryptTarget(db, row.Secret)
			if decErr != nil {
				return "", "", decErr
			}
			parts := strings.SplitN(plain, "\n", 2)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return parts[0], parts[1], nil
			}
		}
	}
	appID, appSecret := os.Getenv("FEISHU_APP_ID"), os.Getenv("FEISHU_APP_SECRET")
	if appID == "" || appSecret == "" {
		return "", "", errors.New("feishu not configured")
	}
	return appID, appSecret, nil
}

func saveProviderSettings(db *gorm.DB, provider string, values map[string]string) error {
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	secret, err := encryptTarget(db, string(raw))
	if err != nil {
		return err
	}
	row := ProviderConfig{Provider: provider, Secret: secret}
	return db.Where("provider = ?", provider).Assign(map[string]interface{}{"secret": secret}).FirstOrCreate(&row).Error
}

func providerSettings(db *gorm.DB, provider string) (map[string]string, error) {
	if db != nil {
		var row ProviderConfig
		if err := db.Where("provider = ?", provider).First(&row).Error; err == nil {
			plain, decErr := decryptTarget(db, row.Secret)
			if decErr != nil {
				return nil, decErr
			}
			values := map[string]string{}
			if err := json.Unmarshal([]byte(plain), &values); err == nil {
				return values, nil
			}
		}
	}
	values := map[string]string{}
	switch provider {
	case ChannelEmail:
		values = map[string]string{"host": os.Getenv("SMTP_HOST"), "port": os.Getenv("SMTP_PORT"), "from_address": os.Getenv("SMTP_FROM_ADDRESS"), "from_name": os.Getenv("SMTP_FROM_NAME"), "username": os.Getenv("SMTP_USERNAME"), "password": os.Getenv("SMTP_PASSWORD")}
	case ChannelSMS:
		values = map[string]string{"webhook_url": os.Getenv("SMS_WEBHOOK_URL"), "webhook_token": os.Getenv("SMS_WEBHOOK_TOKEN")}
	case ChannelQQ:
		values = map[string]string{"app_id": os.Getenv("QQ_BOT_APP_ID"), "app_secret": os.Getenv("QQ_BOT_APP_SECRET"), "api_base": os.Getenv("QQ_BOT_API_BASE")}
	}
	return values, nil
}

func notificationBrand(db *gorm.DB) string {
	values, err := providerSettings(db, "notification_brand")
	if err == nil && strings.TrimSpace(values["name"]) != "" {
		return strings.TrimSpace(values["name"])
	}
	return "提醒事项"
}

func robotNotificationText(db *gorm.DB, item Reminder) string {
	return limitRobotMessage("【"+notificationBrand(db)+"】\n⏰ "+item.Title+"\n", item, ChannelQQ)
}

// DingTalk custom robots can use a simple keyword safety rule. Every message
// deliberately includes “提醒”, allowing a user to set that exact keyword
// without managing a signing secret.
func dingTalkNotificationText(db *gorm.DB, item Reminder) string {
	return limitRobotMessage("【"+notificationBrand(db)+"】\n⏰ 提醒："+item.Title+"\n", item, ChannelDingTalk)
}

// weChatNotificationText is the plain-text body of one WeChat Work robot
// message. The brand prefix keeps messages recognisable inside a shared group;
// no markdown is used because the WeChat plugin renders it as literal text.
func weChatNotificationText(db *gorm.DB, item Reminder) string {
	return limitRobotMessage("【"+notificationBrand(db)+"】\n⏰ 提醒："+item.Title+"\n", item, ChannelWeChat)
}

func limitRobotMessage(prefix string, item Reminder, channel string) string {
	const maxBytes = 2048
	remaining := maxBytes - len(prefix)
	if remaining < 0 {
		return truncateUTF8Bytes(prefix, maxBytes)
	}
	return prefix + truncateUTF8Bytes(renderFinalChannelBody(item, channel), remaining)
}

// A timeout or 5xx may occur after the robot has accepted a message. Retrying
// would then deliver duplicate reminders, so robot sends are deliberately
// recorded as a single attempt and shown as a visible channel error instead.
func doNotRetryExternalSend(err error) error {
	var classified *deliveryError
	if errors.As(err, &classified) {
		// 只有明确的配置/参数错误才保留原 Code；网络超时、5xx、响应解析失败
		// 都可能发生在服务端已接收之后，统一标成 uncertain，禁止编辑后复活。
		if classified.Code == "PROVIDER_CONFIG_INVALID" || classified.Code == "CHANNEL_NOT_BOUND" || classified.Code == "TARGET_DECRYPT_FAILED" {
			return &deliveryError{Code: classified.Code, Message: classified.Message + "（为避免重复发送，未自动重试）", Permanent: true}
		}
	}
	return &deliveryError{Code: "PROVIDER_SEND_UNCERTAIN", Message: "机器人发送结果不确定（为避免重复发送，未自动重试）", Permanent: true}
}

func sendQQ(ctx context.Context, db *gorm.DB, openID string, item Reminder, _ string) (sendResult, error) {
	values, err := providerSettings(db, ChannelQQ)
	if err != nil || values["app_id"] == "" || values["app_secret"] == "" {
		return sendResult{}, &deliveryError{Code: "PROVIDER_CONFIG_INVALID", Message: "QQ 机器人尚未配置", Permanent: true}
	}
	token, err := qqAccessToken(ctx, values)
	if err != nil {
		return sendResult{}, err
	}
	result, err := sendQQMessage(ctx, token, values, openID, robotNotificationText(db, item))
	if err != nil {
		return sendResult{}, doNotRetryExternalSend(err)
	}
	return result, nil
}

func qqAccessToken(ctx context.Context, values map[string]string) (string, error) {
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   string `json:"expires_in"`
	}
	if err := postJSON(ctx, "https://bots.qq.com/app/getAppAccessToken", "", map[string]string{
		"appId": values["app_id"], "clientSecret": values["app_secret"],
	}, &tokenResp); err != nil {
		return "", err
	}
	if tokenResp.AccessToken == "" {
		return "", &deliveryError{Code: "QQ_TOKEN_FAILED", Message: "获取 QQ 机器人访问凭证失败"}
	}
	return tokenResp.AccessToken, nil
}

func sendQQText(ctx context.Context, token string, values map[string]string, openID, content string) error {
	_, err := sendQQMessage(ctx, token, values, openID, content)
	return err
}

func sendQQMessage(ctx context.Context, token string, values map[string]string, openID, content string) (sendResult, error) {
	base := strings.TrimRight(values["api_base"], "/")
	if base == "" {
		base = "https://api.bot.qq.com"
	}
	endpoint := base + "/v2/users/" + url.PathEscape(openID) + "/messages"
	var out struct {
		ID string `json:"id"`
	}
	if err := postJSON(ctx, endpoint, "QQBot "+token, map[string]interface{}{
		"content": content, "msg_type": 0,
	}, &out); err != nil {
		return sendResult{}, err
	}
	return sendResult{ExternalID: out.ID}, nil
}

func postJSON(ctx context.Context, endpoint, token string, payload, out interface{}) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		if strings.Contains(token, " ") {
			req.Header.Set("Authorization", token)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return &deliveryError{Code: "PROVIDER_UNAVAILABLE", Message: "通知服务暂时不可用：" + safeNetworkError(err)}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		permanent := resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests
		return &deliveryError{Code: "PROVIDER_HTTP_" + strconv.Itoa(resp.StatusCode), Message: fmt.Sprintf("通知服务返回 %d", resp.StatusCode), Permanent: permanent}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return &deliveryError{Code: "PROVIDER_RESPONSE_INVALID", Message: "通知服务响应格式无效"}
		}
	}
	return nil
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func safeError(err error) string {
	text := err.Error()
	if len(text) > 160 {
		return text[:160]
	}
	return text
}

// safeNetworkError 避免把 Webhook URL 的 access_token/key/userinfo 写进日志与通知。
func safeNetworkError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if u, parseErr := url.Parse(urlErr.URL); parseErr == nil {
			u.User = nil
			u.RawQuery = ""
			u.Fragment = ""
			return safeError(errors.New(u.Scheme + "://" + u.Host + u.Path))
		}
	}
	return safeError(err)
}

func shanghai() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return loc
}

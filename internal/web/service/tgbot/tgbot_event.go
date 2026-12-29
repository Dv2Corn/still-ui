package tgbot

import (
	"fmt"
	"html"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/mhsanaei/3x-ui/v3/internal/eventbus"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
)

var cachedHostname string

func getHostname() string {
	if cachedHostname != "" {
		return cachedHostname
	}
	h, err := os.Hostname()
	if err != nil {
		cachedHostname = "unknown"
	} else {
		cachedHostname = h
	}
	return cachedHostname
}

// HandleEvent is the eventbus subscriber callback: one kind of event keeps ONE
// live card per admin chat, so a repeat edits it instead of a wall of messages.
func (t *Tgbot) HandleEvent(e eventbus.Event) {
	// Editing the card of the outage before would tell nobody of the next one, which has come after a return.
	if before := eventbus.HealthOpposite(e.Type); before != "" {
		notices.forgetAbout(string(before), e.Subjects())
	}
	if !t.isEventEnabled(e.Type) {
		return
	}
	// Health alerts are de-duplicated before they get here (raised, reminder, resolved): each
	// one is its own message, so a fix never silently overwrites the alert it answers.
	if data, ok := e.Data.(*eventbus.HealthAlertData); ok {
		msg := t.formatHealthAlert(e.Type, data)
		if msg == "" {
			return
		}
		for _, adminID := range adminSnapshot() {
			t.sendNotice(adminID, msg)
		}
		return
	}
	msg := t.formatEventMessage(e)
	if msg == "" {
		return
	}
	kind := t.eventNoticeKind(e)
	for _, adminID := range adminSnapshot() {
		t.liveNotice(adminID, kind, msg)
	}
}

// eventNoticeKind is the live card a repeat of this event edits. A login success
// must not fold into the failure card from the same IP: outcome is part of the key.
func (t *Tgbot) eventNoticeKind(e eventbus.Event) string {
	if e.Type == eventbus.EventLoginAttempt {
		if data, ok := e.Data.(*eventbus.LoginEventData); ok {
			return string(e.Type) + ":" + e.Source + ":" + data.Status
		}
	}
	return string(e.Type) + ":" + strings.Join(e.Subjects(), noticeSubjectSep)
}

func (t *Tgbot) isEventEnabled(eventType eventbus.EventType) bool {
	events, err := t.settingService.GetTgEnabledEvents()
	if err != nil || events == "" {
		return false
	}
	for e := range strings.SplitSeq(events, ",") {
		if strings.TrimSpace(e) == string(eventType) {
			return true
		}
	}
	return false
}

// oneLine keeps a value the panel did not write itself on its own line of an
// alert: control characters and Unicode line separators become spaces.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
}

func (t *Tgbot) formatEventMessage(e eventbus.Event) string {
	host := getHostname()
	header := fmt.Sprintf("<b>📡 %s</b>\n", host)

	switch e.Type {
	case eventbus.EventOutboundDown:
		msg := header + "🔴 " + t.I18nBot("tgbot.messages.eventOutboundDown",
			"Tag=="+e.Source)
		if data, ok := e.Data.(*eventbus.OutboundHealthData); ok {
			if data.Error != "" {
				msg += "\n" + t.I18nBot("tgbot.messages.eventErrorDetail",
					"Error=="+data.Error)
			}
			if data.Delay > 0 {
				msg += "\n" + t.I18nBot("tgbot.messages.eventDelayDetail",
					"Delay=="+fmt.Sprintf("%d", data.Delay))
			}
		}
		return msg + "\n" + t.I18nBot("tgbot.messages.hintOutboundDown")

	case eventbus.EventOutboundUp:
		msg := header + "🟢 " + t.I18nBot("tgbot.messages.eventOutboundUp",
			"Tag=="+e.Source)
		if data, ok := e.Data.(*eventbus.OutboundHealthData); ok && data.Delay > 0 {
			msg += "\n" + t.I18nBot("tgbot.messages.eventDelayDetail",
				"Delay=="+fmt.Sprintf("%d", data.Delay))
		}
		return msg

	case eventbus.EventXrayCrash:
		errStr := ""
		if e.Data != nil {
			errStr = fmt.Sprint(e.Data)
		}
		msg := header + "🔥 " + t.I18nBot("tgbot.messages.eventXrayCrash")
		if errStr != "" {
			msg += "\n" + t.I18nBot("tgbot.messages.eventXrayCrashError", "Error=="+errStr)
		}
		return msg + "\n" + t.I18nBot("tgbot.messages.hintXrayCrash")

	case eventbus.EventNodeDown:
		msg := header + "🔴 " + t.I18nBot("tgbot.messages.eventNodeDown", "Name=="+e.Source)
		if data, ok := e.Data.(*eventbus.NodeHealthData); ok && data.DownReason() != "" {
			msg += "\n" + t.I18nBot("tgbot.messages.eventErrorDetail", "Error=="+oneLine(data.DownReason()))
		}
		return msg + "\n" + t.I18nBot("tgbot.messages.hintNodeDown")

	case eventbus.EventNodeUp:
		msg := header + "🟢 " + t.I18nBot("tgbot.messages.eventNodeUp", "Name=="+e.Source)
		if data, ok := e.Data.(*eventbus.NodeHealthData); ok && data.LatencyMs > 0 {
			msg += "\n" + t.I18nBot("tgbot.messages.eventDelayDetail", "Delay=="+fmt.Sprintf("%d", data.LatencyMs))
		}
		return msg

	case eventbus.EventProbeDown, eventbus.EventProbeUp, eventbus.EventProbeStale:
		data, ok := e.Data.(*eventbus.ProbeHealthData)
		if !ok {
			return ""
		}
		return header + t.formatProbeEvent(e.Type, data)

	case eventbus.EventCPUHigh:
		if data, ok := e.Data.(*eventbus.SystemMetricData); ok {
			tgCpu, err := t.settingService.GetTgCpu()
			if err != nil || tgCpu <= 0 || data.Percent <= float64(tgCpu) {
				return ""
			}
			return header + "🔴 " + t.I18nBot("tgbot.messages.cpuThreshold",
				"Percent=="+strconv.FormatFloat(data.Percent, 'f', 1, 64),
				"Threshold=="+strconv.Itoa(tgCpu)) + "\n" + t.I18nBot("tgbot.messages.hintCpuHigh")
		}
		return ""

	case eventbus.EventMemoryHigh:
		if data, ok := e.Data.(*eventbus.SystemMetricData); ok {
			tgMemory, err := t.settingService.GetTgMemory()
			if err != nil || tgMemory <= 0 || data.Percent <= float64(tgMemory) {
				return ""
			}
			return header + "🔴 " + t.I18nBot("tgbot.messages.memoryThreshold",
				"Percent=="+strconv.FormatFloat(data.Percent, 'f', 1, 64),
				"Threshold=="+strconv.Itoa(tgMemory)) + "\n" + t.I18nBot("tgbot.messages.hintMemoryHigh")
		}
		return ""

	case eventbus.EventClientTrafficHigh:
		data, ok := e.Data.(*eventbus.ClientTrafficData)
		if !ok {
			return ""
		}
		msg := header + "🚦 " + t.I18nBot("tgbot.messages.clientTrafficHigh",
			"Limit=="+strconv.Itoa(data.LimitMB), "Minutes=="+strconv.Itoa(data.Minutes))
		for _, client := range data.Clients {
			msg += "\n" + html.EscapeString(client.Email) + " — " + common.FormatTraffic(client.Bytes)
		}
		if data.More > 0 {
			msg += "\n" + t.I18nBot("tgbot.messages.clientTrafficMore", "Count=="+strconv.Itoa(data.More))
		}
		return msg

	case eventbus.EventSubLeakDetected:
		data, ok := e.Data.(*eventbus.SubLeakData)
		if !ok || len(data.Subscriptions) == 0 {
			return ""
		}
		lines := make([]string, 0, 3*len(data.Subscriptions))
		for _, sub := range data.Subscriptions {
			lines = append(lines, "⚠️ "+t.I18nBot("tgbot.messages.subLeakDetected",
				"Count=="+sub.DistinctIPsLabel(),
				"Limit=="+strconv.Itoa(data.LimitIPs),
				"Hours=="+strconv.Itoa(data.WindowHours)))
			detail := "🔖 <code>" + html.EscapeString(oneLine(eventbus.CleanSubLeakLabel(sub.Label))) + "</code>"
			if clients := sub.Clients(); clients != "" {
				detail += " 👤 " + html.EscapeString(oneLine(clients))
			}
			lines = append(lines, detail)
			if addresses := sub.Addresses(); addresses != "" {
				lines = append(lines, "🌐 "+html.EscapeString(oneLine(addresses)))
			}
		}
		return header + strings.Join(lines, "\n")

	case eventbus.EventLoginAttempt:
		if data, ok := e.Data.(*eventbus.LoginEventData); ok {
			if data.Status == "success" {
				msg := t.I18nBot("tgbot.messages.loginSuccess")
				msg += t.I18nBot("tgbot.messages.hostname", "Hostname=="+host)
				msg += t.I18nBot("tgbot.messages.username", "Username=="+oneLine(data.Username))
				msg += t.I18nBot("tgbot.messages.ip", "IP=="+data.IP)
				msg += t.I18nBot("tgbot.messages.time", "Time=="+data.Time)
				return msg + t.I18nBot("tgbot.messages.hintLoginSuccess")
			}
			msg := t.I18nBot("tgbot.messages.loginFailed")
			msg += t.I18nBot("tgbot.messages.hostname", "Hostname=="+host)
			if data.Reason != "" {
				msg += t.I18nBot("tgbot.messages.reason", "Reason=="+data.Reason)
			}
			msg += t.I18nBot("tgbot.messages.username", "Username=="+oneLine(data.Username))
			msg += t.I18nBot("tgbot.messages.ip", "IP=="+data.IP)
			msg += t.I18nBot("tgbot.messages.time", "Time=="+data.Time)
			return msg + t.I18nBot("tgbot.messages.hintLoginFailed")
		}
		return header + t.I18nBot("tgbot.messages.eventLoginFallback", "Source=="+e.Source)
	}

	return ""
}

// healthAlertKeys names the bot messages of each health alert: while bad, and once fixed.
var healthAlertKeys = map[eventbus.EventType][2]string{
	eventbus.EventXrayDown:      {"alertXrayDown", "alertXrayDownResolved"},
	eventbus.EventXrayFlapping:  {"alertXrayFlapping", "alertXrayFlappingResolved"},
	eventbus.EventProcessMemory: {"alertMemory", "alertMemoryResolved"},
	eventbus.EventDiskHigh:      {"alertDisk", "alertDiskResolved"},
	eventbus.EventCertExpiring:  {"alertCertExpiring", "alertCertRenewed"},
	eventbus.EventBackupFailed:  {"alertBackupFailed", "alertBackupResolved"},
	eventbus.EventNodeSilent:    {"alertNodeSilent", "alertNodeSilentBack"},
}

// healthAlertMessage picks the message and its icon: the problem, or its fix; a certificate
// already past its date says "expired" rather than "expires in -1 days".
func healthAlertMessage(eventType eventbus.EventType, data *eventbus.HealthAlertData) (key, icon string) {
	if eventType == eventbus.EventNodeTraffic && data != nil {
		return nodeTrafficAlertMessage(data)
	}
	if eventType == eventbus.EventSubLeak && data != nil {
		return "alertSubLeak", "⚠️ "
	}
	keys, ok := healthAlertKeys[eventType]
	if !ok || data == nil {
		return "", ""
	}
	switch {
	case data.Phase == "resolved":
		return keys[1], "🟢 "
	case eventType == eventbus.EventCertExpiring && strings.HasPrefix(data.Params["Hours"], "-"):
		return "alertCertExpired", "🔴 "
	}
	return keys[0], "🔴 "
}

// nodeTrafficAlertMessage has three problem wordings: nearing the limit, at it, and at
// it with the node's inbounds turned off until the reset.
func nodeTrafficAlertMessage(data *eventbus.HealthAlertData) (key, icon string) {
	switch {
	case data.Phase == "resolved":
		return "alertNodeTrafficBack", "🟢 "
	case data.Params["Level"] == "warn":
		return "alertNodeTrafficWarn", "⚠️ "
	case data.Params["Action"] == "disable":
		return "alertNodeTrafficLimitOff", "🔴 "
	}
	return "alertNodeTrafficLimit", "🔴 "
}

// formatHealthAlert renders one health alert in the bot's language.
func (t *Tgbot) formatHealthAlert(eventType eventbus.EventType, data *eventbus.HealthAlertData) string {
	key, icon := healthAlertMessage(eventType, data)
	if key == "" {
		return ""
	}
	var params []string
	for k, v := range data.Params {
		params = append(params, k+"=="+oneLine(v))
	}
	msg := fmt.Sprintf("<b>📡 %s</b>\n", html.EscapeString(getHostname())) + icon + t.I18nBot("tgbot.messages."+key, params...)
	if data.Phase == "reminder" && !data.Since.IsZero() {
		msg += "\n⏰ " + t.I18nBot("tgbot.messages.alertStill", "Since=="+data.Since.Local().Format("2006-01-02 15:04"))
	}
	return msg
}

// formatProbeEvent words a reachability probe alert; I18nBot escapes the values
// for HTML mode, oneLine keeps an agent-sent error on its own line.
func (t *Tgbot) formatProbeEvent(eventType eventbus.EventType, data *eventbus.ProbeHealthData) string {
	probe, target := "Probe=="+oneLine(data.Probe), "Target=="+oneLine(data.Target)
	switch eventType {
	case eventbus.EventProbeDown:
		msg := "🔴 " + t.I18nBot("tgbot.messages.eventProbeDown", probe, target)
		if data.Error != "" {
			msg += "\n" + t.I18nBot("tgbot.messages.eventErrorDetail", "Error=="+oneLine(data.Error))
		}
		return msg
	case eventbus.EventProbeUp:
		if data.Target == "" {
			return "🟢 " + t.I18nBot("tgbot.messages.eventProbeBack", probe)
		}
		msg := "🟢 " + t.I18nBot("tgbot.messages.eventProbeUp", probe, target)
		if data.LatencyMs > 0 {
			msg += "\n" + t.I18nBot("tgbot.messages.eventDelayDetail", "Delay=="+strconv.Itoa(data.LatencyMs))
		}
		return msg
	default:
		return "⚠️ " + t.I18nBot("tgbot.messages.eventProbeStale", probe, "Minutes=="+strconv.Itoa(data.SilentFor))
	}
}

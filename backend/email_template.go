package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"strings"
)

//go:embed templates/notification.html
var notificationHTML string

var mailTemplate = template.Must(template.New("notification").Parse(notificationHTML))

type mailField struct{ Label, Value string }
type mailCard struct {
	Title, Status, Codes, Tone string
	Name, Note, Link, Action   string
	Progress                   string
	SuccessWidth, ErrorWidth   string
	Pending                    bool
	Fields                     []mailField
}
type mailView struct {
	Omitted                              int `json:",omitempty"`
	Language, Cluster, Owner, Zone, More string
	Cards                                []mailCard
}

func (n jobNotice) tone() string {
	switch {
	case n.actionFailed || n.failed != 0 || n.exit != 0 || n.event == "entered error state (Eqw)" || n.array != nil && n.array.Errors > 0:
		return "error"
	case n.minutes > 0:
		return "warning"
	case n.ended > 0 && (n.array == nil || n.array.Total > 0 && n.array.Success == n.array.Total):
		return "success"
	default:
		return "info"
	}
}

func (c mailCard) Color() string {
	switch c.Tone {
	case "error":
		return "#b42338"
	case "warning":
		return "#915400"
	case "success":
		return "#087450"
	default:
		return "#1558ba"
	}
}

func (v mailView) plain() string {
	var out strings.Builder
	t := notificationText(v.Language)
	for i, c := range v.Cards {
		if i > 0 {
			out.WriteString("\r\n--------------------\r\n")
		}
		out.WriteString(c.Title)
		if c.Status != "" {
			out.WriteString(": " + c.Status)
		}
		if c.Codes != "" {
			out.WriteString(" (" + c.Codes + ")")
		}
		field := func(label, value string) {
			if value != "" {
				fmt.Fprintf(&out, "\r\n%s: %s", label, value)
			}
		}
		if i == 0 {
			field(t("Cluster"), v.Cluster)
			field(t("User"), v.Owner)
			field(t("Time zone"), v.Zone)
		}
		field(t("Name"), c.Name)
		for _, f := range c.Fields {
			field(f.Label, f.Value)
		}
		field(t("Progress"), c.Progress)
		if c.Note != "" {
			out.WriteString("\r\n" + c.Note)
		}
		field(c.Action, c.Link)
		out.WriteString("\r\n")
	}
	out.WriteString(v.More)
	return out.String()
}

func (v mailView) html() string {
	if len(v.Cards) == 0 {
		return ""
	}
	var out strings.Builder
	if err := mailTemplate.Execute(&out, v); err != nil {
		slog.Warn("notification_template_failed")
		return ""
	}
	return out.String()
}

func queuedHTML(data string) string {
	var v mailView
	if data == "" || json.Unmarshal([]byte(data), &v) != nil {
		return ""
	}
	return v.html()
}

func testMailView(language, cluster, owner string) mailView {
	lang, _, _ := strings.Cut(strings.ToLower(language), ",")
	lang, _, _ = strings.Cut(lang, ";")
	lang, _, _ = strings.Cut(lang, "-")
	lang = strings.TrimSpace(lang)
	labels := map[string][2]string{
		"en": {"Test message", "This test email was requested from your AgeUI profile."},
		"ru": {"Тестовое письмо", "Вы запросили это письмо в настройках профиля AgeUI."},
		"es": {"Mensaje de prueba", "Solicitaste este mensaje de prueba desde tu perfil de AgeUI."},
		"sr": {"Пробна порука", "Затражили сте ову поруку у подешавањима профила AgeUI."},
		"hi": {"परीक्षण ईमेल", "आपने अपनी AgeUI प्रोफ़ाइल से इस परीक्षण ईमेल का अनुरोध किया था।"},
		"zh": {"测试邮件", "您通过 AgeUI 个人资料请求了这封测试邮件。"},
	}
	if _, ok := labels[lang]; !ok {
		lang = "en"
	}
	return mailView{Language: lang, Cluster: mailLabel(cluster), Owner: mailLabel(owner), Cards: []mailCard{{Title: labels[lang][0], Note: labels[lang][1], Tone: "success"}}}
}

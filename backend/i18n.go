package main

import "strings"

var supportedLanguages = map[string]bool{
	"en": true,
	"pl": true,
	"ru": true,
	"de": true,
	"da": true,
	"fr": true,
}

// NormalizeLanguage validates a language code against supported packs, defaulting to Polish ("pl").
func NormalizeLanguage(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	if idx := strings.IndexAny(c, "_-"); idx > 0 {
		c = c[:idx]
	}
	if supportedLanguages[c] {
		return c
	}
	return "pl"
}

var backendTranslations = map[string]map[string]string{
	"pl": {
		"media_image":      "📷 Zdjęcie",
		"media_video":      "🎥 Wideo",
		"media_audio":      "🎵 Audio",
		"media_document":   "📄 Dokument",
		"reaction_msg":     "Zareagował(a) %s na wiadomość",
		"reaction_snippet": "Zareagował(a) %s na: %s",
		"test_notif_title": "WhatsUT — Test powiadomień",
		"test_notif_body":  "Powiadomienia dźwiękowe i znacznik ikony działają poprawnie.",
	},
	"en": {
		"media_image":      "📷 Photo",
		"media_video":      "🎥 Video",
		"media_audio":      "🎵 Audio",
		"media_document":   "📄 Document",
		"reaction_msg":     "Reacted %s to a message",
		"reaction_snippet": "Reacted %s to: %s",
		"test_notif_title": "WhatsUT — Notification test",
		"test_notif_body":  "Sound notifications and icon badge are working properly.",
	},
	"ru": {
		"media_image":      "📷 Фото",
		"media_video":      "🎥 Видео",
		"media_audio":      "🎵 Аудио",
		"media_document":   "📄 Документ",
		"reaction_msg":     "Реакция %s на сообщение",
		"reaction_snippet": "Реакция %s на: %s",
		"test_notif_title": "WhatsUT — Тест уведомлений",
		"test_notif_body":  "Звуковые уведомления и значок на иконке работают корректно.",
	},
	"de": {
		"media_image":      "📷 Foto",
		"media_video":      "🎥 Video",
		"media_audio":      "🎵 Audio",
		"media_document":   "📄 Dokument",
		"reaction_msg":     "Hat mit %s auf eine Nachricht reagiert",
		"reaction_snippet": "Hat mit %s reagiert auf: %s",
		"test_notif_title": "WhatsUT — Benachrichtigungstest",
		"test_notif_body":  "Tonbenachrichtigungen und das App-Symbol-Abzeichen funktionieren einwandfrei.",
	},
	"da": {
		"media_image":      "📷 Foto",
		"media_video":      "🎥 Video",
		"media_audio":      "🎵 Lyd",
		"media_document":   "📄 Dokument",
		"reaction_msg":     "Reagerede %s på en besked",
		"reaction_snippet": "Reagerede %s på: %s",
		"test_notif_title": "WhatsUT — Notifikationstest",
		"test_notif_body":  "Lydnotifikationer og ikonmærke fungerer korrekt.",
	},
	"fr": {
		"media_image":      "📷 Photo",
		"media_video":      "🎥 Vidéo",
		"media_audio":      "🎵 Audio",
		"media_document":   "📄 Document",
		"reaction_msg":     "A réagi %s à un message",
		"reaction_snippet": "A réagi %s à : %s",
		"test_notif_title": "WhatsUT — Test des notifications",
		"test_notif_body":  "Les notifications sonores et le badge d'icône fonctionnent correctement.",
	},
}

// BackendText returns a localized backend string for the given language and key.
func BackendText(lang, key string) string {
	norm := NormalizeLanguage(lang)
	if pack, ok := backendTranslations[norm]; ok {
		if val, found := pack[key]; found {
			return val
		}
	}
	if val, found := backendTranslations["pl"][key]; found {
		return val
	}
	return key
}

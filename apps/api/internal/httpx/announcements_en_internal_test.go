package httpx

import "testing"

// 英語化 R-11: 英語表示の受信者には英語欄、無ければ日本語欄を送る。
func TestAnnouncementMessageForLocale(t *testing.T) {
	in := announcementInput{title: "見出し", body: "本文", titleEn: "Heading", bodyEn: "Body"}
	if msg := announcementMessageFor("id", in, "en"); msg.Title != "Heading" || msg.Body != "Body" {
		t.Fatalf("en: got %q / %q", msg.Title, msg.Body)
	}
	if msg := announcementMessageFor("id", in, "ja"); msg.Title != "見出し" || msg.Body != "本文" {
		t.Fatalf("ja: got %q / %q", msg.Title, msg.Body)
	}
	empty := announcementInput{title: "見出し", body: "本文"}
	if msg := announcementMessageFor("id", empty, "en"); msg.Title != "見出し" || msg.Body != "本文" {
		t.Fatalf("en without English fields: got %q / %q", msg.Title, msg.Body)
	}
	partial := announcementInput{title: "見出し", body: "本文", titleEn: "Heading"}
	if msg := announcementMessageFor("id", partial, "en"); msg.Title != "Heading" || msg.Body != "本文" {
		t.Fatalf("en partial: got %q / %q", msg.Title, msg.Body)
	}
}

func TestOptionalAnnouncementText(t *testing.T) {
	if optionalAnnouncementText("") != nil {
		t.Fatal("empty should be nil")
	}
	if v := optionalAnnouncementText("x"); v == nil || *v != "x" {
		t.Fatal("non-empty should round-trip")
	}
	if !sameOptionalText(nil, "") || sameOptionalText(nil, "x") {
		t.Fatal("nil comparison wrong")
	}
	x := "x"
	if !sameOptionalText(&x, "x") || sameOptionalText(&x, "y") {
		t.Fatal("value comparison wrong")
	}
}

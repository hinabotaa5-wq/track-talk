package httpx

import (
	"context"
	"strings"
	"testing"
)

func TestMedicalParagraphs(t *testing.T) {
	var ja, en []string
	for _, pair := range medicalTemplates {
		ja = append(ja, pair[0])
		en = append(en, pair[1])
	}
	u := translationUnit{source: strings.Join(en, "\n\n"), writer: writerCoach, dir: toJapanese}
	got, err := new(Server).translateOne(context.Background(), translationWork{unit: u})
	if err != nil || got != strings.Join(ja, "\n\n") {
		t.Fatal("template substitution failed")
	}
	if medicalParagraph(u, en[0]+" edited") != "" {
		t.Fatal("accepted edit")
	}
	u.writer = writerAthlete
	if hasMedicalParagraph(u) {
		t.Fatal("exempted athlete text")
	}
}

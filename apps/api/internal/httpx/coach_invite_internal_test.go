package httpx

import "testing"

// 穴調査 2-6：履歴に残す招待コードは先頭2文字と末尾2文字だけにする。
func TestMaskInviteCode(t *testing.T) {
	for in, want := range map[string]string{"ABCD2345": "AB****45", "ABC": "***", "": ""} {
		if got := maskInviteCode(in); got != want {
			t.Fatalf("mask %q = %q want %q", in, got, want)
		}
	}
}

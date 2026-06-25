package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseGlobal(t *testing.T) {
	t.Setenv("AWS_PROFILE", "env-profile")
	got, args, err := parseGlobal([]string{"account", "list", "--profile", "cli-profile", "--timeout", "2m"})
	if err != nil {
		t.Fatal(err)
	}
	if got.profile != "cli-profile" || got.timeout != 2*time.Minute {
		t.Fatalf("unexpected options: %+v", got)
	}
	if strings.Join(args, " ") != "account list" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestAppendProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".aws", "config")
	if err := appendProfile(path, "member", "arn:aws:iam::123456789012:role/Admin", "main", "ap-northeast-1"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "[profile member]") || !strings.Contains(string(b), "source_profile = main") {
		t.Fatalf("unexpected config: %s", b)
	}
	if err := appendProfile(path, "member", "arn", "main", "region"); err == nil {
		t.Fatal("duplicate profile must fail")
	}
}

func TestRequiredArgumentUsesCommandLineValue(t *testing.T) {
	app := &application{}
	got, err := app.requiredArgument([]string{"123456789012"}, 0, "Account ID: ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "123456789012" {
		t.Fatalf("unexpected value: %q", got)
	}
}

func TestRequiredArgumentPromptsWhenMissing(t *testing.T) {
	var output bytes.Buffer
	app := &application{
		input:  bufio.NewReader(strings.NewReader("123456789012\n")),
		output: &output,
	}
	got, err := app.requiredArgument(nil, 0, "Account ID: ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "123456789012" || output.String() != "Account ID: " {
		t.Fatalf("unexpected prompt result: value=%q output=%q", got, output.String())
	}
}

func TestAccountDestination(t *testing.T) {
	tests := []struct {
		name    string
		ouID    string
		ouName  string
		want    string
		wantErr bool
	}{
		{name: "ID", ouID: "ou-abcd-12345678", want: "ou-abcd-12345678"},
		{name: "name", ouName: "Production", want: "Production"},
		{name: "none"},
		{name: "both", ouID: "ou-abcd-12345678", ouName: "Production", wantErr: true},
		{name: "name passed as ID", ouID: "Production", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := accountDestination(tt.ouID, tt.ouName)
			if (err != nil) != tt.wantErr {
				t.Fatalf("accountDestination() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("accountDestination() = %q, want %q", got, tt.want)
			}
		})
	}
}

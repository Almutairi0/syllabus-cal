package main

import "testing"

func TestCourseHeader(t *testing.T) {
	tests := []struct {
		name, text, title, code string
	}{
		{
			name:  "SENG-364 cover page, split code digits",
			text:  `   T4   2022                                      Course Title :        Software Testing & Quality Assurance     Course Code :        SENG   36 4   Program:    Software Engineering   Department:`,
			title: "Software Testing & Quality Assurance",
			code:  "SENG 364",
		},
		{
			name:  "unsplit code with hyphen",
			text:  `Course Title: Programming Languages & Paradigms Course Code: SENG-243 Program: Software Engineering`,
			title: "Programming Languages & Paradigms",
			code:  "SENG 243",
		},
		{
			name: "no header",
			text: `Table of Contents: Content Page A. General Information about the course`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, code := courseHeader(tt.text)
			if title != tt.title || code != tt.code {
				t.Errorf("got title=%q code=%q, want title=%q code=%q", title, code, tt.title, tt.code)
			}
		})
	}
}

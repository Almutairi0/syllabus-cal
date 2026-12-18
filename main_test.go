package main

import (
	"reflect"
	"testing"
)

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
			name:  "labels split inside words by the extractor",
			text:  `   Cours  e Tit  le  :  Software Testing & Quality Assurance  Cour  se Co  de  :  SENG  36  4  Program:  Software Engineering`,
			title: "Software Testing & Quality Assurance",
			code:  "SENG 364",
		},
		{
			name:  "code before title, title ends at Program",
			text:  `Course Code: SENG 243 Course Title: Programming Languages & Paradigms Program: Software Engineering`,
			title: "Programming Languages & Paradigms",
			code:  "SENG 243",
		},
		{
			name:  "Course Name label",
			text:  `Course Name : Database Management Systems Course Code : SENG 351`,
			title: "Database Management Systems",
			code:  "SENG 351",
		},
		{
			name: "labels with no values",
			text: `Course Title : Course Code : Program:`,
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

func TestParseCourseReadsNameFromPDF(t *testing.T) {
	tests := []struct{ file, title, code string }{
		// Built with split text runs, so the extracted cover reads
		// "Cours  e Tit  le : ... Cour  se Co  de : SENG  36  4". The file
		// name has no course code in it, so before the fix the whole file
		// name became the course title and code.
		{"testdata/Course Specifications V2022-Eng.pdf", "Software Testing & Quality Assurance", "SENG 364"},
		{"assets/SENG-243 T104 Course Specifications V2022-Eng.pdf", "Programming Languages & Paradigms", "SENG 243"},
		{"assets/SENG-351 T104 Course Specifications V2022-Eng.pdf", "Database Management Systems", "SENG 351"},
		{"assets/SENG-352 T104 Course Specifications V2022-Eng.pdf", "Software Design & Architecture", "SENG 352"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			c, err := parseCourse(tt.file)
			if err != nil {
				t.Fatal(err)
			}
			if c.Title != tt.title || c.Code != tt.code {
				t.Errorf("got title=%q code=%q, want title=%q code=%q", c.Title, c.Code, tt.title, tt.code)
			}
			if len(c.Activities) == 0 {
				t.Error("no assessment rows parsed")
			}
		})
	}
}

func TestParseRows(t *testing.T) {
	// Real SENG-364 table text, as extracted.
	seng364 := `Assessment Activities   No   Assessment  Activities  *    Assessment  timing   (in   week   no )   Percentage of Total  Assessment Score   1.     Assignment   & Project   10   10 %   2.     Quizzes   3 , 6   05 %   3.     Lab. Assessment   Every  Week   20 %   4   Mid Term Exam   8   15%   5   Final Exam   1 4   50%   * Assessment  Activities`
	tests := []struct {
		name, section string
		want          []Activity
	}{
		{"SENG-364 table", seng364, []Activity{
			{"Assignment & Project", []int{10}, 10},
			{"Quizzes", []int{3, 6}, 5},
			{"Lab. Assessment", []int{1}, 20},
			{"Mid Term Exam", []int{8}, 15},
			{"Final Exam", []int{14}, 50},
		}},
		{"hyphen is two weeks", `2.  Assignments & Projects   2-11   15%`, []Activity{
			{"Assignments & Projects", []int{2, 11}, 15},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseRows(tt.section); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

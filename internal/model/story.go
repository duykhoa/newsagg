package model

import "time"

type Story struct {
	Title          string
	URL            string
	StoryURL       string
	Source         string
	Recap          string
	Points         int
	PublishedAt    time.Time
	RawContent     string
	FullContentTui string
}

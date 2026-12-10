//go:build !plan9

package tui

import (
	"charm.land/lipgloss/v2"
	"github.com/naterator/notes/internal/theme"
)

type markdownRole uint8

const (
	roleText markdownRole = iota
	roleH1
	roleH2
	roleH3
	roleH4
	roleH2Marker
	roleH3Marker
	roleH4Marker
	roleStrong
	roleEmphasis
	roleStrike
	roleCode
	roleCodeBlock
	roleCodeFence
	roleCodeLanguage
	roleLink
	roleURL
	roleImage
	roleTag
	roleListMarker
	roleTaskOpen
	roleTaskDone
	roleTaskDoneText
	roleQuoteBar
	roleQuoteText
	roleRule
	roleMarker
	roleFrontMatterKey
	roleFrontMatterValue
	roleSearch
	roleCurSearch
	roleSyntaxKeyword
	roleSyntaxString
	roleSyntaxNumber
	roleSyntaxComment
	roleSyntaxFunction
	roleSyntaxBuiltin
	roleSyntaxType
	roleSyntaxOperator
	roleSyntaxPunctuation
	markdownRoleCount
)

type markdownRoleColors struct{ foreground, background string }

func markdownRoleFor(span markdownSpan) markdownRole {
	format := span.format
	switch {
	case span.syntax >= markdownSyntaxKeyword && span.syntax <= markdownSyntaxPunctuation:
		return roleSyntaxKeyword + markdownRole(span.syntax-markdownSyntaxKeyword)
	case format&mdCodeBlock != 0:
		return roleCodeBlock
	case format&mdCode != 0:
		return roleCode
	case format&mdTag != 0:
		return roleTag
	case format&mdURL != 0:
		return roleURL
	case format&mdImage != 0:
		return roleImage
	case format&mdLink != 0:
		return roleLink
	case format&mdHeadingMarker != 0:
		switch span.level {
		case 1, 2:
			return roleH2Marker
		case 3:
			return roleH3Marker
		default:
			return roleH4Marker
		}
	case format&mdHeading != 0 && span.level == 1:
		return roleH1
	case format&mdStrong != 0:
		return roleStrong
	case format&mdEmphasis != 0:
		return roleEmphasis
	case format&mdStrike != 0:
		return roleStrike
	case format&mdHeading != 0:
		switch span.level {
		case 3:
			return roleH3
		case 4, 5, 6:
			return roleH4
		default:
			return roleH2
		}
	case format&mdTaskOpen != 0:
		return roleTaskOpen
	case format&mdTaskDone != 0:
		return roleTaskDone
	case format&mdTaskDoneText != 0:
		return roleTaskDoneText
	case format&mdQuoteBar != 0:
		return roleQuoteBar
	case format&mdQuoteText != 0:
		return roleQuoteText
	case format&mdListMarker != 0:
		return roleListMarker
	case format&mdCodeLanguage != 0:
		return roleCodeLanguage
	case format&mdCodeFence != 0:
		return roleCodeFence
	case format&mdFrontMatterKey != 0:
		return roleFrontMatterKey
	case format&mdFrontMatterValue != 0:
		return roleFrontMatterValue
	case format&mdRule != 0:
		return roleRule
	case format&mdMarker != 0:
		return roleMarker
	default:
		return roleText
	}
}

func paletteMarkdownRoles(p theme.Palette) [markdownRoleCount]markdownRoleColors {
	m := p.Markdown
	return [markdownRoleCount]markdownRoleColors{
		roleText:              {foreground: p.Text},
		roleH1:                {foreground: m.H1, background: m.H1Background},
		roleH2:                {foreground: m.H2},
		roleH3:                {foreground: m.H3},
		roleH4:                {foreground: m.H4},
		roleH2Marker:          {foreground: m.H2Marker},
		roleH3Marker:          {foreground: m.H3Marker},
		roleH4Marker:          {foreground: m.H4Marker},
		roleStrong:            {foreground: m.Strong},
		roleEmphasis:          {foreground: m.Emphasis},
		roleStrike:            {foreground: m.Strike},
		roleCode:              {foreground: m.Code, background: m.CodeBackground},
		roleCodeBlock:         {foreground: p.Text, background: m.CodeBlockBackground},
		roleCodeFence:         {foreground: m.CodeFence},
		roleCodeLanguage:      {foreground: m.CodeLanguage},
		roleLink:              {foreground: m.Link},
		roleURL:               {foreground: m.URL},
		roleImage:             {foreground: m.Image},
		roleTag:               {foreground: m.Tag},
		roleListMarker:        {foreground: m.ListMarker},
		roleTaskOpen:          {foreground: m.TaskOpen},
		roleTaskDone:          {foreground: m.TaskDone},
		roleTaskDoneText:      {foreground: m.TaskDoneText},
		roleQuoteBar:          {foreground: m.QuoteBar},
		roleQuoteText:         {foreground: m.QuoteText},
		roleRule:              {foreground: m.Rule},
		roleMarker:            {foreground: m.Marker},
		roleFrontMatterKey:    {foreground: m.FrontMatterKey},
		roleFrontMatterValue:  {foreground: m.FrontMatterValue},
		roleSearch:            {foreground: m.Search, background: m.SearchBackground},
		roleCurSearch:         {foreground: m.CurSearch, background: m.CurSearchBackground},
		roleSyntaxKeyword:     {foreground: m.Syntax.Keyword, background: m.CodeBlockBackground},
		roleSyntaxString:      {foreground: m.Syntax.String, background: m.CodeBlockBackground},
		roleSyntaxNumber:      {foreground: m.Syntax.Number, background: m.CodeBlockBackground},
		roleSyntaxComment:     {foreground: m.Syntax.Comment, background: m.CodeBlockBackground},
		roleSyntaxFunction:    {foreground: m.Syntax.Function, background: m.CodeBlockBackground},
		roleSyntaxBuiltin:     {foreground: m.Syntax.Builtin, background: m.CodeBlockBackground},
		roleSyntaxType:        {foreground: m.Syntax.Type, background: m.CodeBlockBackground},
		roleSyntaxOperator:    {foreground: m.Syntax.Operator, background: m.CodeBlockBackground},
		roleSyntaxPunctuation: {foreground: m.Syntax.Punctuation, background: m.CodeBlockBackground},
	}
}

type markdownRoleStyles struct {
	colors [markdownRoleCount]lipgloss.Style
}

type markdownStyleCache struct {
	scheme, canvas string
	colored        bool
	styles         *markdownRoleStyles
}

func (c *markdownStyleCache) roles(p theme.Palette, scheme, canvas string, colored bool) *markdownRoleStyles {
	if c.styles != nil && c.scheme == scheme && c.canvas == canvas && c.colored == colored {
		return c.styles
	}
	styles := &markdownRoleStyles{}
	if colored {
		for role, values := range paletteMarkdownRoles(p) {
			style := lipgloss.NewStyle()
			if scheme == "terminal-native" && (role == int(roleSearch) || role == int(roleCurSearch)) {
				style = style.Reverse(true)
			} else if values.foreground != "" {
				style = style.Foreground(lipgloss.Color(values.foreground))
			}
			background := values.background
			if background == "" {
				background = canvas
			}
			if background != "" {
				style = style.Background(lipgloss.Color(background))
			}
			styles.colors[role] = style
		}
	}
	*c = markdownStyleCache{scheme: scheme, canvas: canvas, colored: colored, styles: styles}
	return styles
}

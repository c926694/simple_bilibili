package sensitive

import (
	"strings"
	"unicode"
)

type node struct {
	children map[rune]*node
	word     bool
}

type Filter struct{ root node }

func New(words []string) *Filter {
	f := &Filter{}
	for _, word := range words {
		current := &f.root
		for _, ch := range strings.TrimSpace(word) {
			ch = unicode.ToLower(ch)
			if current.children == nil {
				current.children = make(map[rune]*node)
			}
			if current.children[ch] == nil {
				current.children[ch] = &node{}
			}
			current = current.children[ch]
		}
		if current != &f.root {
			current.word = true
		}
	}
	return f
}

func (f *Filter) Contains(text string) bool {
	_, found := f.FindFirst(text)
	return found
}

func (f *Filter) FindFirst(text string) (string, bool) {
	runes := []rune(text)
	for i := range runes {
		if end := f.matchEnd(runes, i); end > i {
			return string(runes[i:end]), true
		}
	}
	return "", false
}

func (f *Filter) Replace(text string) string {
	runes := []rune(text)
	replaced := false
	for i := 0; i < len(runes); {
		end := f.matchEnd(runes, i)
		if end == i {
			i++
			continue
		}
		replaced = true
		for ; i < end; i++ {
			runes[i] = '*'
		}
	}
	if !replaced {
		return text
	}
	return string(runes)
}

func (f *Filter) matchEnd(runes []rune, start int) int {
	current, end := &f.root, start
	for i := start; i < len(runes); i++ {
		current = current.children[unicode.ToLower(runes[i])]
		if current == nil {
			break
		}
		// 同一位置出现多个词时，替换最长的匹配。
		if current.word {
			end = i + 1
		}
	}
	return end
}

var defaultFilter = New([]string{"出售假证", "代开假发票", "买卖银行卡"})

func Mask(text string) string { return defaultFilter.Replace(text) }

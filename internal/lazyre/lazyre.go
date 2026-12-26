package lazyre

import (
	"regexp"
	"sync"
)

type Regexp struct {
	expr string
	once sync.Once
	re   *regexp.Regexp
}

func New(expr string) *Regexp {
	return &Regexp{expr: expr}
}

func (l *Regexp) Get() *regexp.Regexp {
	l.once.Do(func() {
		l.re = regexp.MustCompile(l.expr)
	})
	return l.re
}

func (l *Regexp) MatchString(s string) bool {
	return l.Get().MatchString(s)
}

func (l *Regexp) Match(b []byte) bool {
	return l.Get().Match(b)
}

func (l *Regexp) FindString(s string) string {
	return l.Get().FindString(s)
}

func (l *Regexp) FindStringSubmatch(s string) []string {
	return l.Get().FindStringSubmatch(s)
}

func (l *Regexp) FindStringIndex(s string) []int {
	return l.Get().FindStringIndex(s)
}

func (l *Regexp) FindStringSubmatchIndex(s string) []int {
	return l.Get().FindStringSubmatchIndex(s)
}

func (l *Regexp) FindAllString(s string, n int) []string {
	return l.Get().FindAllString(s, n)
}

func (l *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return l.Get().FindAllStringSubmatch(s, n)
}

func (l *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return l.Get().FindAllStringSubmatchIndex(s, n)
}

func (l *Regexp) FindAllStringIndex(s string, n int) [][]int {
	return l.Get().FindAllStringIndex(s, n)
}

func (l *Regexp) ReplaceAllString(src, repl string) string {
	return l.Get().ReplaceAllString(src, repl)
}

func (l *Regexp) ReplaceAllStringFunc(src string, repl func(string) string) string {
	return l.Get().ReplaceAllStringFunc(src, repl)
}

func (l *Regexp) ReplaceAllLiteralString(src, repl string) string {
	return l.Get().ReplaceAllLiteralString(src, repl)
}

func (l *Regexp) Split(s string, n int) []string {
	return l.Get().Split(s, n)
}

func (l *Regexp) String() string {
	return l.expr
}

func (l *Regexp) SubexpNames() []string {
	return l.Get().SubexpNames()
}

package parser

import (
	"fireball/ast"
	"fireball/core"
	"fireball/lexer"
	"io"
	"slices"
)

type parser struct {
	lexer *lexer.Lexer

	path        string
	diagnostics []core.Diagnostic

	previous lexer.Token
	current  lexer.Token
	next     lexer.Token

	recoverTokens []recoverToken
	recoverFrames []int
}

type recoverToken struct {
	kind lexer.TokenKind
	word string
}

func kindToken(kind lexer.TokenKind) recoverToken {
	return recoverToken{kind: kind}
}

func wordToken(word string) recoverToken {
	return recoverToken{kind: lexer.Identifier, word: word}
}

func (r recoverToken) matches(token lexer.Token) bool {
	return token.Kind == r.kind && (r.word == "" || token.Text == r.word)
}

func Parse(reader io.Reader, path string) (*ast.File, []core.Diagnostic) {
	defer core.Scope()()

	p := parser{
		lexer: lexer.New(reader),
		path:  path,
	}

	p.advance()
	p.advance()

	file := p.parseFile()
	setParent(file)

	return file, p.diagnostics
}

func setParent(node ast.Node) {
	for child := range node.Children() {
		child.SetParent(node)
		setParent(child)
	}
}

// Utils

func (p *parser) expectFunc(predicate func(kind lexer.TokenKind) bool, msg string) int {
	if !predicate(p.current.Kind) {
		return p.error(msg)
	}

	p.advance()
	return -1
}

func (p *parser) expect(kind lexer.TokenKind, msg string) int {
	if p.current.Kind != kind {
		return p.error(msg)
	}

	p.advance()
	return -1
}

func (p *parser) atWord(word string) bool {
	return p.current.Kind == lexer.Identifier && p.current.Text == word
}

func (p *parser) expectWord(word string, msg string) int {
	if !p.atWord(word) {
		return p.error(msg)
	}

	p.advance()
	return -1
}

func (p *parser) advance() lexer.Token {
	p.previous = p.current
	p.current = p.next
	p.next = p.lexer.Next()

	return p.previous
}

func (p *parser) pushRecoverPoint(tokens ...recoverToken) int {
	frameId := len(p.recoverFrames)

	p.recoverFrames = append(p.recoverFrames, len(p.recoverTokens))
	p.recoverTokens = append(p.recoverTokens, tokens...)

	return frameId
}

func (p *parser) popRecoverPoint() {
	lastIndex := len(p.recoverFrames) - 1
	frameStart := p.recoverFrames[lastIndex]

	p.recoverTokens = p.recoverTokens[:frameStart]
	p.recoverFrames = p.recoverFrames[:lastIndex]
}

func (p *parser) error(msg string) int {
	// Report error
	if msg != "" {
		p.reportError(p.current.Range, msg)
	}

	// Synchronize
	return p.synchronize()
}

func (p *parser) reportError(range_ core.Range, msg string) {
	p.diagnostics = append(p.diagnostics, core.Diagnostic{
		Kind:    core.Error,
		Path:    p.path,
		Range:   range_,
		Message: msg,
	})
}

func (p *parser) synchronize() int {
	for p.current.Kind != lexer.EOF {
		for i, start := range slices.Backward(p.recoverFrames) {
			end := len(p.recoverTokens)

			if i < len(p.recoverFrames)-1 {
				end = p.recoverFrames[i+1]
			}

			for j := start; j < end; j++ {
				if p.recoverTokens[j].matches(p.current) {
					return i
				}
			}
		}

		p.advance()
	}

	return 0
}

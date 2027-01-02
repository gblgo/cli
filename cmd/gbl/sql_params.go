// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var sqlMarker = regexp.MustCompile(`^@[\pL_][\pL\pN_]*`)
var dollarQuote = regexp.MustCompile(`^\$([a-zA-Z_][a-zA-Z_0-9]*)?\$`)
var sqlListStart = regexp.MustCompile(`(?i)\bIN\s*\($`)

type sqlParameter struct {
	start  int
	name   string
	binary bool
}

// Scan only SQL outside comments, quoted values, identifiers and PostgreSQL
// dollar strings. Keep byte positions so rendering uses the same decisions.
func sqlParameters(query string) []sqlParameter {
	var params []sqlParameter
	for i := 0; i < len(query); {
		s := query[i:]
		switch {
		case strings.HasPrefix(s, "--") || s[0] == '#' && !strings.HasPrefix(s, "#>") && !strings.HasPrefix(s, "#-"):
			end := strings.IndexByte(s, '\n')
			if end < 0 {
				return params
			}
			i += end + 1
		case strings.HasPrefix(s, "/*"):
			end := strings.Index(s[2:], "*/")
			if end < 0 {
				return params
			}
			i += end + 4
		case s[0] == '\'' || s[0] == '"' || s[0] == '`':
			quote := s[0]
			i++
			for i < len(query) {
				c := query[i]
				i++
				if c == '\\' && i < len(query) {
					i++
					continue
				}
				if c == quote {
					if i < len(query) && query[i] == quote {
						i++
						continue
					}
					break
				}
			}
		case s[0] == '$':
			delim := dollarQuote.FindString(s)
			if delim == "" {
				i++
				continue
			}
			end := strings.Index(s[len(delim):], delim)
			if end < 0 {
				return params
			}
			i += end + 2*len(delim)
		case strings.HasPrefix(s, "@@"):
			i += 2
		case s[0] == '@':
			match := sqlMarker.FindStringIndex(s)
			if match != nil && match[0] == 0 {
				params = append(params, sqlParameter{start: i, name: s[1:match[1]]})
				i += match[1]
			} else {
				i++
			}
		default:
			i++
		}
	}
	return params
}

// GORM's named expression parser also substitutes inside strings and does
// not stop at every operator. Use positional driver bindings for parameters.
// For SQL containing literal @ or ?, force a positional clause.Expr and
// reproduce literal question marks as constant SQL, never as user values.
func (r *databaseEditor) sqlArguments(query string, params []sqlParameter, locals map[string]string) string {
	if len(params) == 0 {
		return strconv.Quote(query)
	}
	var sql strings.Builder
	var args []string
	start := 0
	literal := func(part string) {
		sql.WriteString(part)
		for range strings.Count(part, "?") {
			args = append(args, r.prefixFor("gorm.io/gorm/clause", "clause")+`Expr{SQL:"?"}`)
		}
	}
	for _, p := range params {
		literal(query[start:p.start])
		// GORM expands every slice immediately following '(' into a list.
		// Separate a binary value from that delimiter so the driver gets
		// one []byte, preserving explicit IN (@ids) list expansion.
		if p.binary && p.start > 0 && query[p.start-1] == '(' && !sqlListStart.MatchString(query[:p.start]) {
			sql.WriteByte(' ')
		}
		sql.WriteByte('?')
		args = append(args, locals[p.name])
		start = p.start + 1 + len(p.name)
	}
	literal(query[start:])
	if !strings.Contains(sql.String(), "@") && len(args) == len(params) {
		return strconv.Quote(sql.String()) + "," + strings.Join(args, ",")
	}
	prefix := r.prefixFor("gorm.io/gorm/clause", "clause")
	return fmt.Sprintf(`"?",%sExpr{SQL:%q,Vars:[]any{%s}}`, prefix, sql.String(), strings.Join(args, ","))
}

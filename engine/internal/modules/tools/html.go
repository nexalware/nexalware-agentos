package tools

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// dropped are elements whose content is never text for a reader.
var dropped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true,
	atom.Iframe: true, atom.Object: true, atom.Canvas: true, atom.Select: true, atom.Button: true,
}

// void are elements that never have an end tag.
var void = map[atom.Atom]bool{
	atom.Area: true, atom.Base: true, atom.Br: true, atom.Col: true, atom.Embed: true, atom.Hr: true, atom.Img: true,
	atom.Input: true, atom.Link: true, atom.Meta: true, atom.Source: true, atom.Track: true, atom.Wbr: true,
}

// blocks are elements that start a new line.
var blocks = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Br: true, atom.Li: true, atom.Tr: true, atom.Section: true, atom.Article: true,
	atom.Header: true, atom.Footer: true, atom.Nav: true, atom.Main: true, atom.Aside: true, atom.Blockquote: true,
	atom.Ul: true, atom.Ol: true, atom.Table: true, atom.Hr: true, atom.Dt: true, atom.Dd: true,
	atom.Figcaption: true, atom.Form: true,
}

// headings are the heading elements, by level.
var headings = map[atom.Atom]int{atom.H1: 1, atom.H2: 2, atom.H3: 3, atom.H4: 4, atom.H5: 5, atom.H6: 6}

// fence marks the start and end of a block of code in a page's text.
const fence = "```"

// page is what a web page says: its title, its text with headings, code and links kept in Markdown,
// and the pages on the same site it links to.
type page struct {
	title string
	text  string
	links []*url.URL
}

// anchor is a link whose text is still being read.
type anchor struct {
	start int
	href  string
}

// readPage turns an HTML page at base into a page.
func readPage(body []byte, base *url.URL) page {
	z := html.NewTokenizer(bytes.NewReader(body))
	var title strings.Builder
	var text bytes.Buffer
	var p page
	seen := map[string]bool{}
	inTitle, pre, depth := false, 0, 0
	var skipName string
	var anchors []anchor
	for {
		token := z.Next()
		switch token {
		case html.ErrorToken:
			p.title, p.text = strings.TrimSpace(collapse(title.String())), tidyPage(text.String())
			return p
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			if depth > 0 {
				if token == html.StartTagToken && string(name) == skipName && !void[atom.Lookup(name)] {
					depth++
				}
				continue
			}
			a := atom.Lookup(name)
			attrs, hide := attributes(z, hasAttr)
			switch {
			case a == atom.Title:
				inTitle = token == html.StartTagToken
			case dropped[a] || hide:
				if token == html.StartTagToken && !void[a] {
					skipName, depth = string(name), 1
				}
			case headings[a] > 0:
				text.WriteString("\n\n" + strings.Repeat("#", headings[a]) + " ")
			case a == atom.Pre:
				if pre == 0 {
					text.WriteString("\n\n" + fence + "\n")
				}
				pre++
			case a == atom.Code && pre == 0:
				text.WriteString("`")
			case a == atom.Li:
				text.WriteString("\n- ")
			case a == atom.Td || a == atom.Th:
				text.WriteString(" | ")
			case a == atom.A && token == html.StartTagToken:
				href := ""
				if u := link(base, attrs["href"]); u != nil {
					href = u.String()
					if u.Host == base.Host && !seen[href] {
						seen[href] = true
						p.links = append(p.links, u)
					}
				}
				anchors = append(anchors, anchor{start: text.Len(), href: href})
				if href != "" && pre == 0 {
					text.WriteString("[")
				}
			case a == atom.Br && pre > 0:
				text.WriteString("\n")
			case blocks[a]:
				text.WriteString("\n")
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if depth > 0 {
				if string(name) == skipName {
					depth--
				}
				continue
			}
			a := atom.Lookup(name)
			switch {
			case a == atom.Title:
				inTitle = false
			case headings[a] > 0:
				text.WriteString("\n\n")
			case a == atom.Pre && pre > 0:
				pre--
				if pre == 0 {
					text.Truncate(len(bytes.TrimRight(text.Bytes(), " \t\r\n")))
					text.WriteString("\n" + fence + "\n\n")
				}
			case a == atom.Code && pre == 0:
				text.WriteString("`")
			case a == atom.A && len(anchors) > 0:
				o := anchors[len(anchors)-1]
				anchors = anchors[:len(anchors)-1]
				switch {
				case o.href == "" || pre > 0:
				case strings.TrimSpace(text.String()[o.start+1:]) == "":
					text.Truncate(o.start)
				default:
					text.WriteString("](" + o.href + ")")
				}
			case blocks[a]:
				text.WriteString("\n")
			}
		case html.TextToken:
			switch {
			case inTitle:
				title.Write(z.Text())
			case depth > 0:
			case pre > 0:
				text.Write(z.Text())
			default:
				text.WriteString(collapse(string(z.Text())))
			}
		}
	}
}

// attributes reads the current tag's attributes and whether it is hidden from readers.
func attributes(z *html.Tokenizer, more bool) (map[string]string, bool) {
	attrs := map[string]string{}
	hide := false
	for more {
		var key, value []byte
		key, value, more = z.TagAttr()
		k, v := string(key), string(value)
		attrs[k] = v
		if k == "hidden" || (k == "aria-hidden" && v == "true") ||
			(k == "style" && strings.Contains(strings.ReplaceAll(v, " ", ""), "display:none")) {
			hide = true
		}
	}
	return attrs, hide
}

// link resolves a link on a page to an http or https address without its fragment, or nil.
func link(base *url.URL, href string) *url.URL {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return nil
	}
	ref, err := url.Parse(href)
	if err != nil {
		return nil
	}
	u := base.ResolveReference(ref)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil
	}
	u.Fragment, u.RawFragment = "", ""
	return u
}

// collapse turns runs of spaces and line breaks into one space.
func collapse(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		if s != "" {
			return " "
		}
		return ""
	}
	out := strings.Join(fields, " ")
	if strings.TrimLeft(s[:1], " \t\r\n") == "" {
		out = " " + out
	}
	if strings.TrimRight(s[len(s)-1:], " \t\r\n") == "" {
		out += " "
	}
	return out
}

// tidyPage trims each line, closes up spaces and keeps at most one empty line between blocks; code is kept as it is.
func tidyPage(s string) string {
	var out []string
	empty, code := 0, false
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == fence {
			if !code && empty > 0 && len(out) > 0 {
				out = append(out, "")
			}
			code, empty = !code, 0
			out = append(out, fence)
			continue
		}
		if code {
			out = append(out, strings.TrimRight(line, " \t\r"))
			continue
		}
		line = strings.ReplaceAll(strings.ReplaceAll(strings.Join(strings.Fields(line), " "), "[ ", "["), " ](", "](")
		if line == "" || line == "-" || line == "|" {
			empty++
			continue
		}
		if empty > 0 && len(out) > 0 {
			out = append(out, "")
		}
		empty = 0
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

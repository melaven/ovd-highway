package onramp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovd/internal/domain"
	"ovd/internal/pkg/breaker"
)

const (
	rssUserAgent      = "OVD-Highway/1.0 (work.melaven@gmail.com)"
	rssAcceptHeader   = "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.8"
	rssPollPeriod     = 60 * time.Second
	rssRequestTimeout = 20 * time.Second
)

var (
	rssBlockBreakRe = regexp.MustCompile(`(?i)<(?:br\s*/?|/(?:p|div|li|tr|h[1-6]))>`)
	rssHTMLTagRe    = regexp.MustCompile(`<[^>]*>`)
)

type RSSConnector struct {
	client   *http.Client
	endpoint string
	jobType  string
	breaker  *breaker.Breaker
}

// NewRSSConnectorFor polls an RSS 2.0 or Atom 1.0 feed at feedURL.
func NewRSSConnectorFor(feedURL string) *RSSConnector {
	return &RSSConnector{
		client: &http.Client{
			Timeout: rssRequestTimeout,
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
		endpoint: strings.TrimSpace(feedURL),
		jobType:  "freelance",
		breaker:  breaker.New(breaker.Options{}),
	}
}

func (r *RSSConnector) Name() string {
	return "rss"
}

func (r *RSSConnector) Start(ctx context.Context, signals chan<- domain.RawSignal) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		pollErr := r.breaker.Execute(func() error {
			err := r.poll(ctx, signals)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil
			}
			return err
		})
		if pollErr != nil && ctx.Err() == nil {
			if errors.Is(pollErr, breaker.ErrOpen) {
				log.Printf("rss connector circuit open, skipping poll")
			} else {
				log.Printf("rss connector poll failed: %v", pollErr)
			}
		}

		timer := time.NewTimer(rssPollPeriod)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func (r *RSSConnector) poll(ctx context.Context, signals chan<- domain.RawSignal) error {
	if err := validateRSSURL(r.endpoint); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint, nil)
	if err != nil {
		return fmt.Errorf("create RSS request: %w", err)
	}
	req.Header.Set("User-Agent", rssUserAgent)
	req.Header.Set("Accept", rssAcceptHeader)

	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("request RSS feed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("RSS returned HTTP status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read RSS feed: %w", err)
	}

	items, err := parseRSSFeed(body)
	if err != nil {
		return err
	}

	jobType := r.jobType
	if jobType == "" {
		jobType = "freelance"
	}

	for _, item := range items {
		title := cleanRSSText(item.Title)
		if title == "" {
			continue
		}

		description := cleanRSSText(item.Description)
		text := strings.Join(filterNonEmpty(title, description), "\n")

		signal := domain.RawSignal{
			ID:         uuid.NewString(),
			Source:     "rss",
			URL:        strings.TrimSpace(item.URL),
			Text:       text,
			ReceivedAt: time.Now().UTC(),
			JobType:    jobType,
		}
		select {
		case signals <- signal:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func validateRSSURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("RSS feed URL is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("invalid RSS feed URL %q", raw)
	}
	return nil
}

type parsedFeedItem struct {
	Title       string
	URL         string
	Description string
}

func parseRSSFeed(data []byte) ([]parsedFeedItem, error) {
	var root struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("decode RSS XML: %w", err)
	}

	switch strings.ToLower(root.XMLName.Local) {
	case "rss":
		var doc rssDocument
		if err := xml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("decode RSS 2.0 feed: %w", err)
		}
		items := make([]parsedFeedItem, 0, len(doc.Channel.Items))
		for _, it := range doc.Channel.Items {
			link := strings.TrimSpace(it.Link)
			if link == "" && strings.HasPrefix(strings.TrimSpace(it.GUID), "http") {
				link = strings.TrimSpace(it.GUID)
			}
			desc := it.Description
			if strings.TrimSpace(desc) == "" {
				desc = it.ContentEncoded
			}
			items = append(items, parsedFeedItem{
				Title:       it.Title,
				URL:         link,
				Description: desc,
			})
		}
		return items, nil

	case "feed":
		var feed atomFeed
		if err := xml.Unmarshal(data, &feed); err != nil {
			return nil, fmt.Errorf("decode Atom feed: %w", err)
		}
		items := make([]parsedFeedItem, 0, len(feed.Entries))
		for _, entry := range feed.Entries {
			link := pickAtomLink(entry.Links)
			if link == "" && strings.HasPrefix(strings.TrimSpace(entry.ID), "http") {
				link = strings.TrimSpace(entry.ID)
			}
			desc := entry.Summary
			if strings.TrimSpace(desc) == "" {
				desc = entry.Content
			}
			items = append(items, parsedFeedItem{
				Title:       entry.Title,
				URL:         link,
				Description: desc,
			})
		}
		return items, nil

	default:
		return nil, fmt.Errorf("unsupported feed root element %q", root.XMLName.Local)
	}
}

func pickAtomLink(links []atomLink) string {
	var fallback string
	for _, l := range links {
		href := strings.TrimSpace(l.Href)
		if href == "" {
			continue
		}
		if fallback == "" {
			fallback = href
		}
		rel := strings.ToLower(strings.TrimSpace(l.Rel))
		if rel == "" || rel == "alternate" {
			return href
		}
	}
	return fallback
}

func cleanRSSText(raw string) string {
	s := rssBlockBreakRe.ReplaceAllString(raw, "\n")
	s = rssHTMLTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")

	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, "\n")
}

type rssDocument struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title          string `xml:"title"`
	Link           string `xml:"link"`
	Description    string `xml:"description"`
	ContentEncoded string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	GUID           string `xml:"guid"`
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string     `xml:"title"`
	Links   []atomLink `xml:"link"`
	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
	ID      string     `xml:"id"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

package storage

import (
	"database/sql"
	"fmt"
)

// DomainSummary aggregates one reporting domain: the domain itself, how
// many reports covered it, message volume and compliance, how many distinct
// sending IPs appeared, and the policy published most recently.
type DomainSummary struct {
	Domain            string   `json:"domain"`
	Reports           int      `json:"reports"`
	TotalMessages     int      `json:"total_messages"`
	CompliantMessages int      `json:"compliant_messages"`
	ComplianceRate    *float64 `json:"compliance_rate"`
	FailedMessages    int      `json:"failed_messages"`
	SourceIPs         int      `json:"source_ip_count"`
	PolicyP           string   `json:"policy_p"`
	PolicySP          string   `json:"policy_sp,omitempty"`
	PolicyPCT         int      `json:"policy_pct,omitempty"`
	FirstSeen         int64    `json:"first_seen"`
	LastSeen          int64    `json:"last_seen"`
}

// classify derives the failed count and compliance rate from the totals.
// A domain with no messages (null reports only) keeps a null rate rather
// than claiming 0%.
func (d *DomainSummary) classify() {
	d.FailedMessages = d.TotalMessages - d.CompliantMessages
	if d.FailedMessages < 0 {
		d.FailedMessages = 0
	}
	if d.TotalMessages > 0 {
		rate := float64(d.CompliantMessages) / float64(d.TotalMessages) * 100
		d.ComplianceRate = &rate
	}
}

// DailyStat is one day of a domain's volume, compliant and not.
type DailyStat struct {
	Day       int64 `json:"day"`
	Total     int   `json:"total"`
	Compliant int   `json:"compliant"`
	Failed    int   `json:"failed"`
}

// GetDomainSummaries returns every domain the reports cover, busiest first.
func (s *Storage) GetDomainSummaries() ([]DomainSummary, error) {
	rows, err := s.db.Query(`
		SELECT
			r.domain,
			COUNT(DISTINCT r.id) AS reports,
			COALESCE(SUM(r.total_messages), 0) AS total_messages,
			COALESCE(SUM(r.compliant_messages), 0) AS compliant_messages,
			MIN(r.date_begin) AS first_seen,
			MAX(r.date_begin) AS last_seen,
			COALESCE((
				SELECT rp.policy_p FROM reports rp
				WHERE rp.domain = r.domain
				ORDER BY rp.date_begin DESC LIMIT 1
			), '') AS policy_p,
			COALESCE((
				SELECT rp.policy_sp FROM reports rp
				WHERE rp.domain = r.domain AND rp.policy_sp IS NOT NULL
				ORDER BY rp.date_begin DESC LIMIT 1
			), '') AS policy_sp,
			COALESCE((
				SELECT rp.policy_pct FROM reports rp
				WHERE rp.domain = r.domain AND rp.policy_pct IS NOT NULL
				ORDER BY rp.date_begin DESC LIMIT 1
			), 0) AS policy_pct,
			(
				SELECT COUNT(DISTINCT rec.source_ip)
				FROM records rec
				JOIN reports rr ON rr.id = rec.report_id
				WHERE rr.domain = r.domain
			) AS source_ips
		FROM reports r
		GROUP BY r.domain
		ORDER BY total_messages DESC, r.domain
	`)
	if err != nil {
		return nil, fmt.Errorf("query domain summaries: %w", err)
	}
	defer func() { _ = rows.Close() }()

	summaries := []DomainSummary{}
	for rows.Next() {
		var d DomainSummary
		if err := rows.Scan(
			&d.Domain, &d.Reports, &d.TotalMessages, &d.CompliantMessages,
			&d.FirstSeen, &d.LastSeen,
			&d.PolicyP, &d.PolicySP, &d.PolicyPCT, &d.SourceIPs,
		); err != nil {
			return nil, fmt.Errorf("scan domain summary: %w", err)
		}
		d.classify()
		summaries = append(summaries, d)
	}
	return summaries, nil
}

// GetDomainSummary returns the aggregate for one domain, or sql.ErrNoRows
// when no report names it.
func (s *Storage) GetDomainSummary(domain string) (*DomainSummary, error) {
	var d DomainSummary
	err := s.db.QueryRow(`
		SELECT
			r.domain,
			COUNT(DISTINCT r.id) AS reports,
			COALESCE(SUM(r.total_messages), 0) AS total_messages,
			COALESCE(SUM(r.compliant_messages), 0) AS compliant_messages,
			MIN(r.date_begin) AS first_seen,
			MAX(r.date_begin) AS last_seen,
			COALESCE((
				SELECT rp.policy_p FROM reports rp
				WHERE rp.domain = r.domain
				ORDER BY rp.date_begin DESC LIMIT 1
			), '') AS policy_p,
			COALESCE((
				SELECT rp.policy_sp FROM reports rp
				WHERE rp.domain = r.domain AND rp.policy_sp IS NOT NULL
				ORDER BY rp.date_begin DESC LIMIT 1
			), '') AS policy_sp,
			COALESCE((
				SELECT rp.policy_pct FROM reports rp
				WHERE rp.domain = r.domain AND rp.policy_pct IS NOT NULL
				ORDER BY rp.date_begin DESC LIMIT 1
			), 0) AS policy_pct,
			(
				SELECT COUNT(DISTINCT rec.source_ip)
				FROM records rec
				JOIN reports rr ON rr.id = rec.report_id
				WHERE rr.domain = r.domain
			) AS source_ips
		FROM reports r
		WHERE r.domain = ?
		GROUP BY r.domain
	`, domain).Scan(
		&d.Domain, &d.Reports, &d.TotalMessages, &d.CompliantMessages,
		&d.FirstSeen, &d.LastSeen,
		&d.PolicyP, &d.PolicySP, &d.PolicyPCT, &d.SourceIPs,
	)
	if err != nil {
		return nil, err
	}
	d.classify()
	return &d, nil
}

// GetDomainDaily returns the last days of a domain's volume, oldest first,
// for the trend chart in the domain overview.
func (s *Storage) GetDomainDaily(domain string, days int) ([]DailyStat, error) {
	if days <= 0 {
		days = 30
	}
	rows, err := s.db.Query(`
		SELECT
			(date_begin / 86400) * 86400 AS day,
			COALESCE(SUM(total_messages), 0) AS total,
			COALESCE(SUM(compliant_messages), 0) AS compliant
		FROM reports
		WHERE domain = ?
		GROUP BY day
		ORDER BY day DESC
		LIMIT ?
	`, domain, days)
	if err != nil {
		return nil, fmt.Errorf("query domain daily stats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	daily := []DailyStat{}
	for rows.Next() {
		var d DailyStat
		if err := rows.Scan(&d.Day, &d.Total, &d.Compliant); err != nil {
			return nil, fmt.Errorf("scan daily stat: %w", err)
		}
		d.Failed = d.Total - d.Compliant
		if d.Failed < 0 {
			d.Failed = 0
		}
		daily = append(daily, d)
	}
	// Query is newest first for the LIMIT; the chart reads oldest first.
	for i, j := 0, len(daily)-1; i < j; i, j = i+1, j-1 {
		daily[i], daily[j] = daily[j], daily[i]
	}
	return daily, nil
}

// GetReportsForDomain lists the most recent reports of one domain.
func (s *Storage) GetReportsForDomain(domain string, limit, offset int) ([]ReportSummary, error) {
	rows, err := s.db.Query(`
		SELECT id, report_id, org_name, domain,
		       date_begin, date_end,
		       total_messages, compliant_messages,
		       policy_p
		FROM reports
		WHERE domain = ?
		ORDER BY date_begin DESC
		LIMIT ? OFFSET ?
	`, domain, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("query domain reports: %w", err)
	}
	defer func() { _ = rows.Close() }()

	reports := []ReportSummary{}
	for rows.Next() {
		var r ReportSummary
		if err := rows.Scan(
			&r.ID, &r.ReportID, &r.OrgName, &r.Domain,
			&r.DateBegin, &r.DateEnd,
			&r.TotalMessages, &r.CompliantMessages,
			&r.PolicyP,
		); err != nil {
			return nil, fmt.Errorf("scan domain report: %w", err)
		}
		r.classify()
		reports = append(reports, r)
	}
	return reports, nil
}

// ErrDomainNotFound reports a domain no stored report names.
var ErrDomainNotFound = sql.ErrNoRows

package vulnlist

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

const defaultSheet = "Уязвимости"

const dateLayout = "02.01.2006"

// Row represents a single row from the vullist Excel file (legacy API).
type Row struct {
	Headers []string
	Values  []string
}

// Parse reads the Excel file bytes and returns all rows as Vulnerability structs.
func Parse(data []byte) ([]Vulnerability, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open excel: %w", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("no sheets in workbook")
	}

	// Try default sheet name first, fallback to the first sheet
	sheetName := defaultSheet
	if _, err := f.GetSheetIndex(sheetName); err != nil {
		sheetName = sheets[0]
	}

	rows, err := f.GetRows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("read rows from sheet %q: %w", sheetName, err)
	}

	if len(rows) == 0 {
		return nil, fmt.Errorf("no rows in sheet %q", sheetName)
	}

	// Find the header row — the first row that contains "Идентификатор" in column 0.
	// Some Excel files have title/subtitle rows before the actual header row.
	headerRowIdx := 0
	for i, row := range rows {
		if len(row) > 0 && strings.TrimSpace(row[0]) == "Идентификатор" {
			headerRowIdx = i
			break
		}
	}

	headers := normalizeHeaders(rows[headerRowIdx])
	// Build a map from header -> last index (handles duplicate headers)
	headerIndex := buildHeaderIndex(headers)

	var result []Vulnerability

	for i := headerRowIdx + 1; i < len(rows); i++ {
		row := rows[i]
		if isEmptyRow(row) {
			continue
		}

		v, err := rowToVulnerability(row, headerIndex)
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		// Skip rows where all meaningful fields are empty
		// (e.g. continuation rows that only fill MitigationMeasures
		// but have no ID, Name, or Description).
		if v.ID == "" && v.Name == "" && v.Description == "" && v.SoftwareVendor == "" {
			continue
		}
		result = append(result, v)
	}

	return result, nil
}

// buildHeaderIndex maps each header name to its first occurrence index.
// For duplicate column names (e.g. "Идентификатор" and "Наименование" appear
// twice in the header row), the first occurrence is used.
func buildHeaderIndex(headers []string) map[string]int {
	idx := make(map[string]int, len(headers))
	for i, h := range headers {
		if _, exists := idx[h]; !exists {
			idx[h] = i // first index wins for duplicates
		}
	}
	return idx
}

// rowToVulnerability converts a single row of string values into a Vulnerability struct.
func rowToVulnerability(row []string, headerIndex map[string]int) (Vulnerability, error) {
	get := func(name string) string {
		if i, ok := headerIndex[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	getDate := func(name string) time.Time {
		val := get(name)
		if val == "" {
			return time.Time{}
		}
		t, err := time.Parse(dateLayout, val)
		if err != nil {
			return time.Time{}
		}
		return t
	}

	return Vulnerability{
		ID:                       get("Идентификатор"),
		Name:                     get("Наименование уязвимости"),
		Description:              get("Описание уязвимости"),
		SoftwareVendor:           get("Вендор ПО"),
		SoftwareName:             get("Название ПО"),
		SoftwareVersion:          get("Версия ПО"),
		SoftwareType:             get("Тип ПО"),
		OSAndHardwarePlatform:    get("Наименование ОС и тип аппаратной платформы"),
		VulnerabilityClass:       get("Класс уязвимости"),
		DetectionDate:            getDate("Дата выявления"),
		CVSS2:                    get("CVSS 2.0"),
		CVSS3:                    get("CVSS 3.0"),
		CVSS4:                    get("CVSS 4.0"),
		DangerLevel:              get("Уровень опасности уязвимости"),
		MitigationMeasures:       get("Возможные меры по устранению"),
		VulnerabilityStatus:      get("Статус уязвимости"),
		ExploitExists:            get("Наличие эксплойта"),
		RemediationInfo:          get("Информация об устранении"),
		Sources:                  get("Ссылки на источники"),
		OtherVulnerabilityIDs:    get("Идентификаторы других систем описания уязвимостей"),
		AdditionalInfo:           get("Прочая информация"),
		InfoIncidentsConnection:  get("Связь с инцидентами ИБ"),
		ExploitationMethod:       get("Способ эксплуатации"),
		RemediationMethod:        get("Способ устранения"),
		PublicationDate:          getDate("Дата публикации"),
		LastUpdateDate:           getDate("Дата последнего обновления"),
		ExploitationConsequences: get("Последствия эксплуатации уязвимости"),
		VulnerabilityState:       get("Состояние уязвимости"),
		CWEDescription:           get("Описание ошибки CWE"),
		CWEType:                  get("Тип ошибки CWE"),
	}, nil
}

// ToDocumentContent converts a Vulnerability into the document content format:
// "header1 : value1\nheader2 : value2\n..."
func ToDocumentContent(v Vulnerability) string {
	var sb strings.Builder
	sb.WriteString("Идентификатор")
	sb.WriteString(" : ")
	sb.WriteString(v.ID)
	sb.WriteString("\n")
	sb.WriteString("Наименование уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.Name)
	sb.WriteString("\n")
	sb.WriteString("Описание уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.Description)
	sb.WriteString("\n")
	sb.WriteString("Вендор ПО")
	sb.WriteString(" : ")
	sb.WriteString(v.SoftwareVendor)
	sb.WriteString("\n")
	sb.WriteString("Название ПО")
	sb.WriteString(" : ")
	sb.WriteString(v.SoftwareName)
	sb.WriteString("\n")
	sb.WriteString("Версия ПО")
	sb.WriteString(" : ")
	sb.WriteString(v.SoftwareVersion)
	sb.WriteString("\n")
	sb.WriteString("Тип ПО")
	sb.WriteString(" : ")
	sb.WriteString(v.SoftwareType)
	sb.WriteString("\n")
	sb.WriteString("Наименование ОС и тип аппаратной платформы")
	sb.WriteString(" : ")
	sb.WriteString(v.OSAndHardwarePlatform)
	sb.WriteString("\n")
	sb.WriteString("Класс уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.VulnerabilityClass)
	sb.WriteString("\n")
	sb.WriteString("Дата выявления")
	sb.WriteString(" : ")
	sb.WriteString(v.DetectionDate.Format(dateLayout))
	sb.WriteString("\n")
	sb.WriteString("CVSS 2.0")
	sb.WriteString(" : ")
	sb.WriteString(v.CVSS2)
	sb.WriteString("\n")
	sb.WriteString("CVSS 3.0")
	sb.WriteString(" : ")
	sb.WriteString(v.CVSS3)
	sb.WriteString("\n")
	sb.WriteString("CVSS 4.0")
	sb.WriteString(" : ")
	sb.WriteString(v.CVSS4)
	sb.WriteString("\n")
	sb.WriteString("Уровень опасности уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.DangerLevel)
	sb.WriteString("\n")
	sb.WriteString("Возможные меры по устранению")
	sb.WriteString(" : ")
	sb.WriteString(v.MitigationMeasures)
	sb.WriteString("\n")
	sb.WriteString("Статус уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.VulnerabilityStatus)
	sb.WriteString("\n")
	sb.WriteString("Наличие эксплойта")
	sb.WriteString(" : ")
	sb.WriteString(v.ExploitExists)
	sb.WriteString("\n")
	sb.WriteString("Информация об устранении")
	sb.WriteString(" : ")
	sb.WriteString(v.RemediationInfo)
	sb.WriteString("\n")
	sb.WriteString("Ссылки на источники")
	sb.WriteString(" : ")
	sb.WriteString(v.Sources)
	sb.WriteString("\n")
	sb.WriteString("Идентификаторы других систем описания уязвимостей")
	sb.WriteString(" : ")
	sb.WriteString(v.OtherVulnerabilityIDs)
	sb.WriteString("\n")
	sb.WriteString("Прочая информация")
	sb.WriteString(" : ")
	sb.WriteString(v.AdditionalInfo)
	sb.WriteString("\n")
	sb.WriteString("Связь с инцидентами ИБ")
	sb.WriteString(" : ")
	sb.WriteString(v.InfoIncidentsConnection)
	sb.WriteString("\n")
	sb.WriteString("Способ эксплуатации")
	sb.WriteString(" : ")
	sb.WriteString(v.ExploitationMethod)
	sb.WriteString("\n")
	sb.WriteString("Способ устранения")
	sb.WriteString(" : ")
	sb.WriteString(v.RemediationMethod)
	sb.WriteString("\n")
	sb.WriteString("Дата публикации")
	sb.WriteString(" : ")
	sb.WriteString(v.PublicationDate.Format(dateLayout))
	sb.WriteString("\n")
	sb.WriteString("Дата последнего обновления")
	sb.WriteString(" : ")
	sb.WriteString(v.LastUpdateDate.Format(dateLayout))
	sb.WriteString("\n")
	sb.WriteString("Последствия эксплуатации уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.ExploitationConsequences)
	sb.WriteString("\n")
	sb.WriteString("Состояние уязвимости")
	sb.WriteString(" : ")
	sb.WriteString(v.VulnerabilityState)
	sb.WriteString("\n")
	sb.WriteString("Описание ошибки CWE")
	sb.WriteString(" : ")
	sb.WriteString(v.CWEDescription)
	sb.WriteString("\n")
	sb.WriteString("Тип ошибки CWE")
	sb.WriteString(" : ")
	sb.WriteString(v.CWEType)
	return sb.String()
}

// ToDocumentTitle extracts the identifier (ID field) as the document title.
func ToDocumentTitle(v Vulnerability) string {
	return v.ID
}

// cardPlaceholder is the "no data" marker used throughout the vullist file.
// Fields containing only it are left out of the card.
const cardPlaceholder = "Данные уточняются"

// cardScoreRe extracts "<score>" out of "базовая оценка CVSS 2.0 составляет 10".
var cardScoreRe = regexp.MustCompile(`(?i)CVSS\s*([0-9.]+)\s*составляет\s*([0-9]+(?:[.,][0-9]+)?)`)

// ToCard renders a vulnerability as a compact card: one sentence per filled
// field, empty (and placeholder) fields are skipped.
//
// BDU:2014-00002 — <name>. Вендор: ... Продукт: ... Тип: ...
// Затронутые версии: ... Описание: ... Класс: ... Ошибка CWE: ...
// CVSS 2.0: 10.0 (AV:N/...), Критический уровень опасности. ...
// Статус: ...; эксплойт: ... Источники: ... Выявлена 18.08.2013, ...
func ToCard(v Vulnerability) string {
	versions := cleanVersions(v.SoftwareVersion, v.SoftwareName)
	if versions == "" {
		// The version column may be empty while the affected platforms list
		// still carries the versions ("D-Link Corp. DSR-500 1.02b11 MIPS64").
		versions = cleanVersions(v.OSAndHardwarePlatform, v.SoftwareVendor+" "+v.SoftwareName)
	}

	cvss := []string{
		cardCVSS("CVSS 2.0", v.CVSS2, v.DangerLevel),
		cardCVSS("CVSS 3.0", v.CVSS3, v.DangerLevel),
		cardCVSS("CVSS 4.0", v.CVSS4, v.DangerLevel),
	}

	// The danger level is mentioned once: attached to the first CVSS sentence,
	// or rendered as a field of its own when no CVSS is available.
	dangerPart := ""
	if level := cardDangerLevel(v.DangerLevel); level != "" {
		attached := false
		for i := range cvss {
			if cvss[i] == "" {
				continue
			}
			cvss[i] += ", " + level
			attached = true
			break
		}
		if !attached {
			dangerPart = "Уровень опасности: " + level
		}
	}

	parts := []string{
		cardHeader(v.ID, v.Name),
		cardField("Вендор", v.SoftwareVendor),
		cardField("Продукт", v.SoftwareName),
		cardField("Тип", v.SoftwareType),
		cardField("Затронутые версии", versions),
		cardField("Описание", v.Description),
		cardField("Класс", v.VulnerabilityClass),
		cardField("Ошибка CWE", cardCWE(v.CWEDescription, v.CWEType)),
		cvss[0], cvss[1], cvss[2], dangerPart,
		cardField("Эксплуатация", v.ExploitationMethod),
		cardField("Последствия", v.ExploitationConsequences),
		cardField("Меры", v.MitigationMeasures),
		cardField("Способ устранения", v.RemediationMethod),
		cardStatus(v),
		cardField("Источники", cardSources(v.OtherVulnerabilityIDs, v.Sources)),
		cardField("Прочая информация", v.AdditionalInfo),
		cardField("Связь с инцидентами ИБ", v.InfoIncidentsConnection),
		cardDates(v),
	}

	return joinCardParts(parts)
}

// cardHeader builds the leading "ID — Name" sentence.
func cardHeader(id, name string) string {
	id, name = strings.TrimSpace(id), strings.TrimSpace(name)
	switch {
	case id != "" && name != "":
		return id + " — " + name
	case id != "":
		return id
	default:
		return name
	}
}

// cardField returns "label: value", or an empty string when the value is blank
// or just the "Данные уточняются" placeholder.
func cardField(label, value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, cardPlaceholder) {
		return ""
	}
	return label + ": " + value
}

// cardCWE prefers the readable CWE description, falling back to the CWE code.
func cardCWE(desc, code string) string {
	desc, code = strings.TrimSpace(desc), strings.TrimSpace(code)
	switch {
	case desc != "" && code != "" && !strings.Contains(desc, code):
		return desc + " (" + code + ")"
	case desc != "":
		return desc
	default:
		return code
	}
}

// cardDangerLevel strips the trailing "(...)" from the danger level text:
// "Критический уровень опасности (базовая оценка CVSS 2.0 составляет 10)"
// becomes "Критический уровень опасности".
func cardDangerLevel(danger string) string {
	danger = strings.TrimSpace(danger)
	if i := strings.Index(danger, "("); i >= 0 {
		danger = strings.TrimSpace(danger[:i])
	}
	return danger
}

// cardCVSS renders "CVSS <ver>: <score> (<vector>)". The score is taken from
// the danger level wording, so it is attributed to the right CVSS version.
// Returns an empty string when neither score nor vector is present.
func cardCVSS(label, vector, danger string) string {
	version := strings.TrimPrefix(label, "CVSS ")

	score := ""
	for _, m := range cardScoreRe.FindAllStringSubmatch(danger, -1) {
		if strings.TrimSpace(m[1]) == version {
			score = normalizeScore(m[2])
		}
	}

	vector = strings.TrimSpace(vector)
	if score == "" && vector == "" {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(label + ": ")
	switch {
	case score != "" && vector != "":
		sb.WriteString(score + " (" + vector + ")")
	case score != "":
		sb.WriteString(score)
	default:
		sb.WriteString(vector)
	}
	return sb.String()
}

// normalizeScore turns "10" into "10.0" and fixes a comma decimal separator.
func normalizeScore(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// cardStatus merges status, exploit availability, remediation info and state
// into a single "Статус: a; b; c" sentence.
func cardStatus(v Vulnerability) string {
	var items []string
	if s := strings.TrimSpace(v.VulnerabilityStatus); s != "" && !isCardPlaceholder(s) {
		items = append(items, s)
	}
	if e := strings.TrimSpace(v.ExploitExists); e != "" && !isCardPlaceholder(e) {
		items = append(items, "эксплойт: "+e)
	}
	if r := strings.TrimSpace(v.RemediationInfo); r != "" && !isCardPlaceholder(r) {
		items = append(items, r)
	}
	if st := strings.TrimSpace(v.VulnerabilityState); st != "" && !isCardPlaceholder(st) {
		items = append(items, "состояние: "+st)
	}
	if len(items) == 0 {
		return ""
	}
	return "Статус: " + strings.Join(items, "; ")
}

// isCardPlaceholder reports whether the value carries no information.
func isCardPlaceholder(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), cardPlaceholder)
}

// cardSources joins the external system IDs and the source links.
func cardSources(ids, sources string) string {
	ids, sources = strings.TrimSpace(ids), strings.TrimSpace(sources)
	switch {
	case ids != "" && sources != "":
		return ids + "; " + sources
	case ids != "":
		return ids
	default:
		return sources
	}
}

// cardDates renders "Выявлена 18.08.2013, опубликована 07.07.2016, ...".
func cardDates(v Vulnerability) string {
	var items []string
	if !v.DetectionDate.IsZero() {
		items = append(items, "Выявлена "+v.DetectionDate.Format(dateLayout))
	}
	if !v.PublicationDate.IsZero() {
		items = append(items, "опубликована "+v.PublicationDate.Format(dateLayout))
	}
	if !v.LastUpdateDate.IsZero() {
		items = append(items, "обновлена "+v.LastUpdateDate.Format(dateLayout))
	}
	return strings.Join(items, ", ")
}

// cleanVersions drops repeated "(<product>)" suffixes and duplicates from a
// comma separated list: "1.02b11 (DSR-500), 1.02b25 (DSR-500)" becomes
// "1.02b11, 1.02b25".
func cleanVersions(list, product string) string {
	if trimmed := strings.TrimSpace(product); trimmed != "" {
		list = strings.ReplaceAll(list, " ("+trimmed+")", "")
	}

	var out []string
	seen := make(map[string]bool)
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return strings.Join(out, ", ")
}

// joinCardParts joins the non-empty parts into sentences, adding a trailing
// dot to each part.
func joinCardParts(parts []string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.HasSuffix(part, ".") {
			part += "."
		}
		out = append(out, part)
	}
	return strings.Join(out, " ")
}

// isEmptyRow checks if a row is entirely empty.
func isEmptyRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

// normalizeHeaders trims whitespace from header names.
func normalizeHeaders(headers []string) []string {
	result := make([]string, len(headers))
	for i, header := range headers {
		result[i] = strings.TrimSpace(header)
	}
	return result
}

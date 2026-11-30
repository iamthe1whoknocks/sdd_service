package vulnlist

import (
	"os"
	"strings"
	"testing"
	"time"
)

const testXlsxPath = "vullist-short.xlsx"

func loadTestFile(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(testXlsxPath)
	if err != nil {
		t.Fatalf("read test file: %v", err)
	}
	return data
}

func TestParse_NoError(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}
	if len(vulns) == 0 {
		t.Fatal("Parse() returned 0 vulnerabilities")
	}
}

func TestParse_FirstRecord(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}
	if len(vulns) == 0 {
		t.Fatal("no records parsed")
	}

	v := vulns[0]
	if v.ID != "BDU:2014-00001" {
		t.Errorf("ID = %q, want %q", v.ID, "BDU:2014-00001")
	}
	if v.Name != "Уязвимость микропрограммного обеспечения программируемого логического контроллера Schneider Electric Modicon Quantum, позволяющая злоумышленнику получить авторизованный доступ к устройству" {
		t.Errorf("Name = %q, want %q", v.Name, "Уязвимость микропрограммного обеспечения программируемого логического контроллера Schneider Electric Modicon Quantum, позволяющая злоумышленнику получить авторизованный доступ к устройству")
	}
	if v.SoftwareVendor != "Schneider Electric" {
		t.Errorf("SoftwareVendor = %q, want %q", v.SoftwareVendor, "Schneider Electric")
	}
	if v.SoftwareName != "Modicon Quantum" {
		t.Errorf("SoftwareName = %q, want %q", v.SoftwareName, "Modicon Quantum")
	}
	if v.SoftwareVersion != "4.6 (Modicon Quantum)" {
		t.Errorf("SoftwareVersion = %q, want %q", v.SoftwareVersion, "4.6 (Modicon Quantum)")
	}
	if v.VulnerabilityClass != "Уязвимость архитектуры" {
		t.Errorf("VulnerabilityClass = %q, want %q", v.VulnerabilityClass, "Уязвимость архитектуры")
	}
	if v.DangerLevel != "Критический уровень опасности (базовая оценка CVSS 2.0 составляет 10)" {
		t.Errorf("DangerLevel = %q, want %q", v.DangerLevel, "Критический уровень опасности (базовая оценка CVSS 2.0 составляет 10)")
	}
	if v.CVSS2 != "AV:N/AC:L/Au:N/C:C/I:C/A:C" {
		t.Errorf("CVSS2 = %q, want %q", v.CVSS2, "AV:N/AC:L/Au:N/C:C/I:C/A:C")
	}
	if v.ExploitExists != "Существует" {
		t.Errorf("ExploitExists = %q, want %q", v.ExploitExists, "Существует")
	}
	if v.VulnerabilityStatus != "Подтверждена производителем" {
		t.Errorf("VulnerabilityStatus = %q, want %q", v.VulnerabilityStatus, "Подтверждена производителем")
	}
	if v.CWEType != "CWE-259" {
		t.Errorf("CWEType = %q, want %q", v.CWEType, "CWE-259")
	}
}

func TestParse_DateParsing(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	v := vulns[0]
	if v.DetectionDate.IsZero() {
		t.Error("DetectionDate should not be zero")
	}
	expectedDetection := time.Date(2011, 12, 17, 0, 0, 0, 0, time.UTC)
	if !v.DetectionDate.Equal(expectedDetection) {
		t.Errorf("DetectionDate = %v, want %v", v.DetectionDate, expectedDetection)
	}

	if v.PublicationDate.IsZero() {
		t.Error("PublicationDate should not be zero")
	}
	expectedPub := time.Date(2016, 7, 7, 0, 0, 0, 0, time.UTC)
	if !v.PublicationDate.Equal(expectedPub) {
		t.Errorf("PublicationDate = %v, want %v", v.PublicationDate, expectedPub)
	}

	if v.LastUpdateDate.IsZero() {
		t.Error("LastUpdateDate should not be zero")
	}
	expectedUpdate := time.Date(2016, 11, 28, 0, 0, 0, 0, time.UTC)
	if !v.LastUpdateDate.Equal(expectedUpdate) {
		t.Errorf("LastUpdateDate = %v, want %v", v.LastUpdateDate, expectedUpdate)
	}
}

func TestParse_EmptyFields(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	v := vulns[0]
	// CVSS 3.0 and 4.0 are empty in the first record
	if v.CVSS3 != "" {
		t.Errorf("CVSS3 should be empty, got %q", v.CVSS3)
	}
	if v.CVSS4 != "" {
		t.Errorf("CVSS4 should be empty, got %q", v.CVSS4)
	}
	if v.ExploitationConsequences != "" {
		t.Errorf("ExploitationConsequences should be empty, got %q", v.ExploitationConsequences)
	}
}

func TestParse_MultipleRecords(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	if len(vulns) != 3 {
		t.Errorf("expected 3 records, got %d", len(vulns))
	}

	// Second record
	v2 := vulns[1]
	if v2.ID != "BDU:2014-00002" {
		t.Errorf("record[1] ID = %q, want %q", v2.ID, "BDU:2014-00002")
	}
	if v2.SoftwareVendor != "D-Link Corp." {
		t.Errorf("record[1] SoftwareVendor = %q, want %q", v2.SoftwareVendor, "D-Link Corp.")
	}
	if v2.SoftwareName != "DSR-500" {
		t.Errorf("record[1] SoftwareName = %q, want %q", v2.SoftwareName, "DSR-500")
	}
	if v2.CWEType != "CWE-592" {
		t.Errorf("record[1] CWEType = %q, want %q", v2.CWEType, "CWE-592")
	}

	// Third record
	v3 := vulns[2]
	if v3.ID != "BDU:2014-00003" {
		t.Errorf("record[2] ID = %q, want %q", v3.ID, "BDU:2014-00003")
	}
	if v3.SoftwareVendor != "Opera Software ASA" {
		t.Errorf("record[2] SoftwareVendor = %q, want %q", v3.SoftwareVendor, "Opera Software ASA")
	}
	if v3.SoftwareName != "Opera" {
		t.Errorf("record[2] SoftwareName = %q, want %q", v3.SoftwareName, "Opera")
	}
	if v3.CWEType != "CWE-20" {
		t.Errorf("record[2] CWEType = %q, want %q", v3.CWEType, "CWE-20")
	}
}

func TestParse_SkipsEmptyRows(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	// All returned records should have at least one meaningful field
	for i, v := range vulns {
		if v.ID == "" && v.Name == "" && v.Description == "" {
			t.Errorf("row %d: all key fields empty — row should have been skipped", i)
		}
	}
}

func TestToDocumentTitle(t *testing.T) {
	v := Vulnerability{
		ID:   "BDU:2014-00001",
		Name: "Test vulnerability",
	}

	title := ToDocumentTitle(v)
	if title != "BDU:2014-00001" {
		t.Errorf("ToDocumentTitle() = %q, want %q", title, "BDU:2014-00001")
	}
}

func TestToDocumentTitle_EmptyID(t *testing.T) {
	v := Vulnerability{
		ID:   "",
		Name: "Test vulnerability",
	}

	title := ToDocumentTitle(v)
	if title != "" {
		t.Errorf("ToDocumentTitle() = %q, want empty string", title)
	}
}

func TestToDocumentContent(t *testing.T) {
	v := Vulnerability{
		ID:             "BDU:2014-00001",
		Name:           "Test vulnerability",
		Description:    "Test description",
		SoftwareVendor: "Test Vendor",
	}

	content := ToDocumentContent(v)

	if !strings.Contains(content, "Идентификатор : BDU:2014-00001") {
		t.Errorf("content missing ID: %q", content)
	}
	if !strings.Contains(content, "Наименование уязвимости : Test vulnerability") {
		t.Errorf("content missing Name: %q", content)
	}
	if !strings.Contains(content, "Описание уязвимости : Test description") {
		t.Errorf("content missing Description: %q", content)
	}
	if !strings.Contains(content, "Вендор ПО : Test Vendor") {
		t.Errorf("content missing Vendor: %q", content)
	}
}

func TestParse_RowCount(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	if len(vulns) != 3 {
		t.Errorf("expected 3 records, got %d", len(vulns))
	}
}

func TestParse_HeadersNormalization(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	// All fields should be accessible without panic
	if len(vulns) == 0 {
		t.Fatal("no records to check")
	}

	for _, v := range vulns {
		_ = v.ID
		_ = v.Name
		_ = v.Description
		_ = v.SoftwareVendor
		_ = v.SoftwareName
		_ = v.SoftwareVersion
		_ = v.CVSS2
		_ = v.CWEType
		_ = v.PublicationDate
		_ = v.LastUpdateDate
		_ = v.DetectionDate
	}
}

func TestToCard(t *testing.T) {
	v := Vulnerability{
		ID:                      "BDU:2014-00002",
		Name:                    "Уязвимость маршрутизатора D-Link DSR-500",
		Description:             "Скрипт не фильтрует поле «Password»",
		SoftwareVendor:          "D-Link Corp.",
		SoftwareName:            "DSR-500",
		SoftwareVersion:         "1.02b11 (DSR-500), 1.02b25 (DSR-500), 1.02b11 (DSR-500)",
		SoftwareType:            "ПО сетевого программно-аппаратного средства",
		VulnerabilityClass:      "Уязвимость кода",
		DetectionDate:           time.Date(2013, 8, 18, 0, 0, 0, 0, time.UTC),
		CVSS2:                   "AV:N/AC:L/Au:N/C:C/I:C/A:C",
		DangerLevel:             "Критический уровень опасности (базовая оценка CVSS 2.0 составляет 10)",
		MitigationMeasures:      "Обновить программное обеспечение до версии 1.09B50 или выше",
		VulnerabilityStatus:     "Подтверждена производителем",
		ExploitExists:           "Существует",
		RemediationInfo:         "Уязвимость устранена",
		Sources:                 "http://www.exploit-db.com/papers/30061/",
		OtherVulnerabilityIDs:   "CVE-2013-5946, Bugtraq ID:64172",
		InfoIncidentsConnection: cardPlaceholder,
		ExploitationMethod:      cardPlaceholder,
		RemediationMethod:       "Обновление программного обеспечения",
		PublicationDate:         time.Date(2016, 7, 7, 0, 0, 0, 0, time.UTC),
		LastUpdateDate:          time.Date(2017, 6, 21, 0, 0, 0, 0, time.UTC),
		VulnerabilityState:      "Опубликована",
		CWEDescription:          "Проблемы обхода аутентификации (CWE-592)",
		CWEType:                 "CWE-592",
	}

	want := "BDU:2014-00002 — Уязвимость маршрутизатора D-Link DSR-500. " +
		"Вендор: D-Link Corp. " +
		"Продукт: DSR-500. " +
		"Тип: ПО сетевого программно-аппаратного средства. " +
		"Затронутые версии: 1.02b11, 1.02b25. " +
		"Описание: Скрипт не фильтрует поле «Password». " +
		"Класс: Уязвимость кода. " +
		"Ошибка CWE: Проблемы обхода аутентификации (CWE-592). " +
		"CVSS 2.0: 10.0 (AV:N/AC:L/Au:N/C:C/I:C/A:C), Критический уровень опасности. " +
		"Меры: Обновить программное обеспечение до версии 1.09B50 или выше. " +
		"Способ устранения: Обновление программного обеспечения. " +
		"Статус: Подтверждена производителем; эксплойт: Существует; Уязвимость устранена; состояние: Опубликована. " +
		"Источники: CVE-2013-5946, Bugtraq ID:64172; http://www.exploit-db.com/papers/30061/. " +
		"Выявлена 18.08.2013, опубликована 07.07.2016, обновлена 21.06.2017."

	if got := ToCard(v); got != want {
		t.Errorf("ToCard() mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestToCard_OmitsPlaceholdersAndEmptyFields(t *testing.T) {
	v := Vulnerability{
		ID:                       "BDU:2014-00002",
		ExploitationMethod:       cardPlaceholder,
		InfoIncidentsConnection:  cardPlaceholder,
		AdditionalInfo:           "",
		ExploitationConsequences: "",
		CVSS3:                    "",
		CVSS4:                    "",
	}

	card := ToCard(v)
	for _, unwanted := range []string{cardPlaceholder, "Эксплуатация:", "Связь с инцидентами ИБ:", "Прочая информация:", "Последствия:", "CVSS 3.0", "CVSS 4.0"} {
		if strings.Contains(card, unwanted) {
			t.Errorf("card should not contain %q: %q", unwanted, card)
		}
	}
	if !strings.HasPrefix(card, "BDU:2014-00002") {
		t.Errorf("card should start with the ID, got %q", card)
	}
}

func TestToCard_CVSS3Score(t *testing.T) {
	v := Vulnerability{
		ID:          "BDU:2021-00001",
		CVSS3:       "AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
		DangerLevel: "Критический уровень опасности (базовая оценка CVSS 3.0 составляет 9.8)",
	}

	card := ToCard(v)
	if !strings.Contains(card, "CVSS 3.0: 9.8 (AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H), Критический уровень опасности.") {
		t.Errorf("card missing CVSS 3.0 sentence: %q", card)
	}
	if strings.Contains(card, "CVSS 2.0") {
		t.Errorf("card should not contain CVSS 2.0: %q", card)
	}
	if strings.Contains(card, "Уровень опасности:") {
		t.Errorf("danger level should be attached to the CVSS sentence: %q", card)
	}
}

func TestToCard_DangerLevelWithoutCVSS(t *testing.T) {
	v := Vulnerability{
		ID:          "BDU:2021-00002",
		DangerLevel: "Высокий уровень опасности",
	}

	card := ToCard(v)
	if !strings.Contains(card, "Уровень опасности: Высокий уровень опасности.") {
		t.Errorf("card missing standalone danger level: %q", card)
	}
}

func TestToCard_ScoreFromDangerLevel(t *testing.T) {
	// The vector is missing but the danger level wording carries the score.
	v := Vulnerability{
		ID:          "BDU:2021-00005",
		DangerLevel: "Высокий уровень опасности (базовая оценка CVSS 3.0 составляет 7.5)",
	}

	card := ToCard(v)
	if !strings.Contains(card, "CVSS 3.0: 7.5, Высокий уровень опасности.") {
		t.Errorf("card should take the score from the danger level: %q", card)
	}
}

func TestToCard_CWEWithoutDescription(t *testing.T) {
	v := Vulnerability{ID: "BDU:2021-00003", CWEType: "CWE-20"}

	card := ToCard(v)
	if !strings.Contains(card, "Ошибка CWE: CWE-20.") {
		t.Errorf("card should fall back to the CWE code: %q", card)
	}
}

func TestToCard_HeaderFallbacks(t *testing.T) {
	if got := ToCard(Vulnerability{ID: "BDU:2021-00004"}); got != "BDU:2021-00004." {
		t.Errorf("ID-only card = %q, want %q", got, "BDU:2021-00004.")
	}
	if got := ToCard(Vulnerability{Name: "Уязвимость без идентификатора"}); got != "Уязвимость без идентификатора." {
		t.Errorf("Name-only card = %q, want %q", got, "Уязвимость без идентификатора.")
	}
}

func TestToCard_FromParsedFile(t *testing.T) {
	data := loadTestFile(t)
	vulns, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse() returned error: %v", err)
	}

	v := vulns[1] // BDU:2014-00002
	card := ToCard(v)

	for _, want := range []string{
		"BDU:2014-00002 —",
		"Вендор: D-Link Corp.",
		"Продукт: DSR-500.",
		"CVSS 2.0: 10.0 (AV:N/AC:L/Au:N/C:C/I:C/A:C), Критический уровень опасности.",
		"Ошибка CWE: Проблемы обхода аутентификации (CWE-592).",
		"Статус: Подтверждена производителем; эксплойт: Существует; Уязвимость устранена; состояние: Опубликована.",
		"Выявлена 18.08.2013, опубликована 07.07.2016, обновлена 21.06.2017.",
	} {
		if !strings.Contains(card, want) {
			t.Errorf("card missing %q:\n%s", want, card)
		}
	}

	if strings.Contains(card, cardPlaceholder) {
		t.Errorf("card should not contain the %q placeholder:\n%s", cardPlaceholder, card)
	}
	if strings.Contains(card, "(DSR-500)") {
		t.Errorf("card should not repeat the product name in versions:\n%s", card)
	}
}

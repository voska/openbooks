package export

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/voska/openbooks/internal/ledger"
)

type sheetData struct {
	name    string
	headers []string
	rows    [][]string
}

// buildCPAWorkbook generates a styled multi-tab Excel (.xlsx) CPA workpaper workbook
// using pure-Go excelize/v2 (CGO_ENABLED=0).
func buildCPAWorkbook(sheets []sheetData) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Color: "#FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"#1F4E78"}, Pattern: 1},
	})

	for idx, sh := range sheets {
		sheetName := sh.name
		if idx == 0 {
			if err := f.SetSheetName("Sheet1", sheetName); err != nil {
				return nil, fmt.Errorf("rename default sheet: %w", err)
			}
		} else {
			if _, err := f.NewSheet(sheetName); err != nil {
				return nil, fmt.Errorf("create sheet %s: %w", sheetName, err)
			}
		}

		for colIdx, h := range sh.headers {
			cell, _ := excelize.CoordinatesToCellName(colIdx+1, 1)
			_ = f.SetCellValue(sheetName, cell, h)
			_ = f.SetCellStyle(sheetName, cell, cell, headerStyle)
		}
		for rowIdx, r := range sh.rows {
			for colIdx, val := range r {
				cell, _ := excelize.CoordinatesToCellName(colIdx+1, rowIdx+2)
				_ = f.SetCellValue(sheetName, cell, val)
			}
		}
		if len(sh.headers) > 0 {
			lastCol, _ := excelize.ColumnNumberToName(len(sh.headers))
			_ = f.SetColWidth(sheetName, "A", lastCol, 18)
			_ = f.SetPanes(sheetName, &excelize.Panes{
				Freeze:      true,
				YSplit:      1,
				TopLeftCell: "A2",
				ActivePane:  "bottomLeft",
			})
		}
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, fmt.Errorf("encode xlsx workbook: %w", err)
	}
	return buf.Bytes(), nil
}

// buildCPASummaryPDF builds a clean, self-contained PDF 1.4 executive summary report
// with zero external dependencies (opens cleanly in macOS Preview, Acrobat, and browsers).
func buildCPASummaryPDF(
	ent ledger.Entity,
	taxYear int,
	sanity ledger.SanityCheckReport,
	pnlAcc, pnlCash ledger.ProfitAndLossReport,
	bs ledger.BalanceSheetReport,
	cf ledger.CashFlowReport,
	r1099 ledger.Report1099,
) []byte {
	lines := []string{
		fmt.Sprintf("OPENBOOKS CPA TAX-PREPARER EXECUTIVE SUMMARY — %d", taxYear),
		strings.Repeat("=", 72),
		fmt.Sprintf("Entity:       %s (%s)", ent.LegalName, ent.Slug),
		fmt.Sprintf("Structure:    %s  |  Tax Form: %s  |  Basis: %s  |  CCY: %s", ent.EntityType, ent.TaxForm, ent.DefaultBasis, ent.FunctionalCurrency),
		fmt.Sprintf("Ready Gate:   ready=%t", sanity.Ready),
		"",
		"1. PROFIT & LOSS SUMMARY",
		fmt.Sprintf("   Accrual:   Revenue %s | Expenses %s | Net Income %s", pnlAcc.TotalRevenue.Amount, pnlAcc.TotalExpenses.Amount, pnlAcc.NetIncome.Amount),
		fmt.Sprintf("   Cash:      Revenue %s | Expenses %s | Net Income %s", pnlCash.TotalRevenue.Amount, pnlCash.TotalExpenses.Amount, pnlCash.NetIncome.Amount),
		"",
		"2. BALANCE SHEET (AS OF DEC 31)",
		fmt.Sprintf("   Assets:    %s", bs.TotalAssets.Amount),
		fmt.Sprintf("   Liab+Eq:   %s  (Balanced: %t)", bs.TotalLiabilitiesAndEquity.Amount, bs.Balanced),
		"",
		"3. CASH FLOW STATEMENT (INDIRECT)",
		fmt.Sprintf("   Operating: %s | Investing: %s | Financing: %s", cf.OperatingCashFlow.Amount, cf.InvestingCashFlow.Amount, cf.FinancingCashFlow.Amount),
		fmt.Sprintf("   Opening:   %s -> Ending: %s  (Tied Out: %t)", cf.OpeningCash.Amount, cf.EndingCash.Amount, cf.TiedOut),
		"",
		"4. VENDOR 1099 COMPLIANCE",
		fmt.Sprintf("   Threshold: %s (%s)", r1099.Threshold.Amount, r1099.RuleCitation),
		fmt.Sprintf("   Filings:   %d required  |  Missing W-9 Alerts: %d", r1099.FilingRequired, r1099.MissingW9Count),
		"",
		"5. PRE-EXPORT TIE-OUT CHECKS",
	}
	for _, chk := range sanity.Checks {
		status := "PASS"
		if !chk.Passed {
			status = "FAIL"
		}
		lines = append(lines, fmt.Sprintf("   [%s] %-26s %s", status, chk.Name, chk.Detail))
	}
	return renderSimplePDF(lines)
}

// renderSimplePDF creates a standards-compliant single-page PDF 1.4 using built-in Type1 Courier font.
func renderSimplePDF(lines []string) []byte {
	var stream bytes.Buffer
	stream.WriteString("BT\n/F1 9 Tf\n42 756 Td\n13 TL\n")
	for i, ln := range lines {
		esc := pdfEscape(ln)
		if i == 0 {
			fmt.Fprintf(&stream, "(%s) Tj\n", esc)
		} else {
			fmt.Fprintf(&stream, "T* (%s) Tj\n", esc)
		}
	}
	stream.WriteString("ET\n")
	streamBytes := stream.Bytes()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 6)

	writeObj := func(num int, body string) {
		offsets[num] = pdf.Len()
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>")
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(streamBytes), string(streamBytes)))

	xrefStart := pdf.Len()
	pdf.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefStart)
	return pdf.Bytes()
}

func pdfEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 32 || r > 126 {
			b.WriteByte('?')
			continue
		}
		if r == '(' || r == ')' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

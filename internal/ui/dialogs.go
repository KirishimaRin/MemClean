package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
)

// ConfirmCleanNative opens a native OS confirmation dialog (used when cleanup
// is triggered from the system tray or a global hotkey while the main window is hidden).
// Returns (confirmed, dontAskAgain).
func ConfirmCleanNative(parent *mygo.Window, st StoreState) (bool, bool) {
	tr := StringsFor(st.Settings.General.Language)
	msg := fmt.Sprintf(
		tr.ConfirmMessage,
		st.Settings.Regions.Count(),
		FormatPercent(st.Snapshot.Physical.Percent),
	)
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageQuestion,
		Title:         tr.AppName,
		Message:       tr.ConfirmTitle,
		Detail:        msg,
		Buttons:       []string{tr.BtnCancel, tr.ConfirmProceed},
		DefaultButton: 1,
		CancelButton:  0,
		CheckboxLabel: tr.ConfirmDontAsk,
	})
	if err != nil {
		return false, false
	}
	return res.Button == 1, res.CheckboxChecked
}

// ShouldNotifyClean reports whether a cleanup outcome merits a system notification.
// Fully denied or failed batches must never emit a misleading "Memory Cleaned" toast.
func ShouldNotifyClean(res CleanResult) bool {
	return res.Outcome != OutcomeDenied && res.Outcome != OutcomeFailed
}

// FormatCleanNotification returns the localized notification title and body for a CleanResult.
func FormatCleanNotification(res CleanResult, lang Language) (string, string, bool) {
	if !ShouldNotifyClean(res) {
		return "", "", false
	}
	tr := StringsFor(lang)
	if res.Outcome == OutcomePartial {
		if res.ReleasedBytes > 0 {
			return tr.NotifPartialTitle, fmt.Sprintf(tr.NotifPartialBody, FormatBytes(res.ReleasedBytes)), true
		}
		return tr.NotifPartialTitle, FormatCleanNotice(res, lang), true
	}
	body := fmt.Sprintf(tr.NotifNoReleaseBody, FormatPercent(res.After.Physical.Percent))
	if res.ComparisonUnavailable {
		body = fmt.Sprintf(tr.StatusNoComparison, res.Timestamp.Format("15:04:05"))
	} else if res.ReleasedBytes > 0 {
		body = fmt.Sprintf(
			tr.NotifCleanedBody,
			FormatBytes(res.ReleasedBytes),
			FormatPercent(res.Before.Physical.Percent),
			FormatPercent(res.After.Physical.Percent),
		)
	}
	return tr.NotifCleanedTitle, body, true
}

// ShowCleanNotification displays a Windows system notification summarizing the
// memory freed during a cleanup pass, suppressing denied/failed batches.
func ShowCleanNotification(res CleanResult, lang Language, iconPNG []byte, onClick func()) {
	title, body, ok := FormatCleanNotification(res, lang)
	if !ok || !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    "memclean-last-clean",
		Title: title,
		Body:  body,
		Image: iconPNG,
	})
	if onClick != nil {
		n.OnClick(onClick)
	}
	_ = n.Show()
}

// ConfirmClearLogsNative asks confirmation before permanently clearing history and log files.
func ConfirmClearLogsNative(parent *mygo.Window, lang Language) bool {
	tr := StringsFor(lang)
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageWarning,
		Title:         tr.AppName,
		Message:       tr.ClearLogsConfirmTitle,
		Detail:        tr.ClearLogsConfirmBody,
		Buttons:       []string{tr.BtnCancel, tr.BtnClearLogs},
		DefaultButton: 0,
		CancelButton:  0,
	})
	return err == nil && res.Button == 1
}

// FormatLogsPlainText formats cleaning history entries for clipboard export.
func FormatLogsPlainText(logs []CleanLogEntry, lang Language) string {
	tr := StringsFor(lang)
	var b strings.Builder
	for _, e := range logs {
		src := tr.SourceLabels[e.Source]
		if src == "" {
			src = string(e.Source)
		}
		fmt.Fprintf(&b, "[%s] %-14s freed %-10s (%s -> %s)",
			e.Timestamp.Format("2006-01-02 15:04:05"),
			src,
			FormatBytes(e.ReleasedBytes),
			FormatPercent(e.BeforePercent),
			FormatPercent(e.AfterPercent),
		)
		if e.Message != "" {
			fmt.Fprintf(&b, " | %s", e.Message)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

package examtype

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	canonicalTimestampPattern = regexp.MustCompile(`^\d{8}_\d{4,6}$`)
	legacyPentacamPattern     = regexp.MustCompile(`(?i)^.+_(OD|OS|OE)_\d{8}_\d{6}$`)
	filenameExamPattern       = examAliasPattern()
	filenameEyePattern        = regexp.MustCompile(`(?i)(^|[[:space:]_-])(OD|OE|OS|AO)([[:space:]_-]|$)`)
	labelSeparators           = regexp.MustCompile(`[_[:space:]]+`)
)

// examAliasPattern matches any filename alias of All as a whole
// word; "_" and spaces inside an alias match any run of either.
func examAliasPattern() *regexp.Regexp {
	var aliases []string
	for _, exam := range All {
		for _, alias := range exam.FilenameAliases {
			aliases = append(aliases, labelSeparators.ReplaceAllString(regexp.QuoteMeta(alias), `[_[:space:]]+`))
		}
	}
	sort.Slice(aliases, func(i, j int) bool { return len(aliases[i]) > len(aliases[j]) })
	return regexp.MustCompile(`(?i)(^|[[:space:]_-])(` + strings.Join(aliases, "|") + `)([[:space:]_-]|$)`)
}

// FromFilename reads the exam contract key and eye a canonical
// ("<LABEL>__<EYE>__<PATIENT>__...__<YYYYMMDD_HHMM[SS]>.<ext>") or legacy
// free-form filename encodes. Filename only: no content is read.
func FromFilename(
	filename string,
) (string, string, bool) {
	filename = filepath.Base(strings.TrimSpace(filename))
	parts := strings.Split(filename, "__")

	if len(parts) >= 4 && canonicalTimestampPattern.MatchString(
		strings.TrimSuffix(parts[len(parts)-1], filepath.Ext(filename)),
	) && strings.TrimSpace(strings.Join(parts[2:len(parts)-1], "__")) != "" {
		if exam, ok := FromFilenameLabel(parts[0]); ok {
			if exam.ForcedEye != "" {
				return exam.Key, exam.ForcedEye, true
			}
			if eye, ok := NormalizeEye(parts[1]); ok {
				return exam.Key, eye, true
			}
		}
	}

	// Legacy Pentacam exports omit the exam label and end in
	// "_<EYE>_DDMMYYYY_HHMMSS".
	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	if legacyPentacamPattern.MatchString(stem) {
		match := legacyPentacamPattern.FindStringSubmatch(stem)
		if eye, ok := NormalizeEye(match[1]); ok {
			return Pentacam, eye, true
		}
	}

	examMatch := filenameExamPattern.FindStringSubmatch(stem)
	if examMatch == nil {
		return "", "", false
	}

	exam, ok := FromFilenameLabel(labelSeparators.ReplaceAllString(examMatch[2], "_"))
	if !ok {
		return "", "", false
	}
	if exam.ForcedEye != "" {
		return exam.Key, exam.ForcedEye, true
	}

	eyeMatch := filenameEyePattern.FindStringSubmatch(stem)
	if eyeMatch == nil {
		return "", "", false
	}
	eye, ok := NormalizeEye(eyeMatch[2])
	return exam.Key, eye, ok
}

// EyeFromFilename returns the eye encoded in a canonical or legacy filename; a
// name "<label>__<EYE>..." whose label is not an exam type (EXAME, the
// canonical name of an unknown type) still yields its eye segment.
func EyeFromFilename(
	filename string,
) string {
	if _, eye, ok := FromFilename(filename); ok {
		return eye
	}

	parts := strings.Split(filename, "__")

	if len(parts) < 2 {
		return ""
	}

	if eye, ok := NormalizeEye(parts[1]); ok {
		return eye
	}
	return ""
}

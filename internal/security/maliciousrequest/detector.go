package maliciousrequest

import (
	"net/url"
	"regexp"
	"strings"
)

type Attack string

const (
	AttackXSSScript     Attack = "xss_script"
	AttackXSSTag        Attack = "xss_tag"
	AttackXSSHandler    Attack = "xss_handler"
	AttackXSSJavascript Attack = "xss_javascript"
	AttackSqliUnion     Attack = "sqli_union"
	AttackSqliInfo      Attack = "sqli_info_schema"
	AttackSqliTime      Attack = "sqli_time"
	AttackSqliFile      Attack = "sqli_file"
	AttackSqliCmdshell  Attack = "sqli_cmdshell"
	AttackSqliTautology Attack = "sqli_tautology"
	AttackSqliStatement Attack = "sqli_statement"
	AttackJndi          Attack = "jndi"
	AttackPhpWrapper    Attack = "php_wrapper"
	AttackPhpTag        Attack = "php_tag"
	AttackNullByte      Attack = "null_byte"
	AttackSensitiveFile Attack = "sensitive_file"
	AttackPathProbe     Attack = "path_probe"
	AttackScannerUA     Attack = "scanner_ua"
)

var (
	sensitiveFiles = []string{
		"/etc/passwd",
		"/etc/shadow",
		"boot.ini",
		"win.ini",
		"/proc/self/environ",
	}
	pathProbeSegments = []string{
		".env",
		".git",
		"wp-admin",
		"wp-login.php",
		"phpmyadmin",
		"eval-stdin.php",
		"actuator",
		"cgi-bin",
		".aws",
		"server-status",
		"boaform",
		"hnap1",
		"invokefunction",
	}
	scannerUserAgents = []string{
		"sqlmap",
		"nikto",
		"nmap",
		"masscan",
		"acunetix",
		"nessus",
		"nuclei",
		"dirbuster",
		"gobuster",
		"wpscan",
		"zgrab",
		"havij",
		"openvas",
	}

	reXSSScript     = regexp.MustCompile(`(?i)<\s*script`)
	reXSSTag        = regexp.MustCompile(`(?i)<\s*(?:iframe|object|embed|svg)(?:[\s/>])`)
	reXSSHandler    = regexp.MustCompile(`(?i)(?:onerror|onload|onclick|onmouseover|onfocus|ontoggle)\s*=`)
	reJsCall        = regexp.MustCompile(`(?i)^javascript:\s*[A-Za-z_$][\w$]*\s*\(`)
	reUnion         = regexp.MustCompile(`(?i)\bunion(?:\s|/\*\*/)+select\b`)
	reInfoSchema    = regexp.MustCompile(`(?i)information_schema`)
	reCatalog       = regexp.MustCompile(`(?i)\b(?:pg_catalog|pg_toast|tempdb|sysdatabases)\b`)
	reInfoFunc      = regexp.MustCompile(`(?i)\b(?:connection_id|current_user|db_name|schema_name)\s*\(`)
	reBenchmark     = regexp.MustCompile(`(?i)\bbenchmark\s*\(`)
	rePgSleep       = regexp.MustCompile(`(?i)\bpg_sleep\s*\(`)
	reWaitfor       = regexp.MustCompile(`(?i)\bwaitfor\s+delay\b`)
	reSleepArg      = regexp.MustCompile(`(?i)\bsleep\s*\(\s*[^)\s]`)
	reSelectSleep   = regexp.MustCompile(`(?i)(?:select|;)\s+(?:benchmark|if|sleep)\s*\(`)
	reOutfile       = regexp.MustCompile(`(?i)\binto\s+outfile\b`)
	reDumpfile      = regexp.MustCompile(`(?i)\binto\s+dumpfile\b`)
	reLoadFile      = regexp.MustCompile(`(?i)\bload_file\s*\(`)
	reCmdshell      = regexp.MustCompile(`(?i)xp_cmdshell`)
	reIifExec       = regexp.MustCompile(`(?i)\biif\s*\(|\bexec(?:ute)?\s+master\.`)
	reTautology     = regexp.MustCompile(`(?i)'\s*or\s*'1'\s*=\s*'1|"\s*or\s*"1"\s*=\s*"1`)
	reSelectFrom    = regexp.MustCompile(`(?i)\bselect\s+(?:\*|[A-Za-z_][\w.]{0,63})\s+from\s+[A-Za-z_][\w.]{0,63}\b`)
	reStacked       = regexp.MustCompile(`(?i);\s*(?:alter|create|truncate|update|rename|replace|delete|desc|drop|insert|select|load|declare|open|shutdown)\b`)
	reDropTable     = regexp.MustCompile(`(?i)\b(?:drop|truncate|alter)\s+table\b`)
	reMysqlComment  = regexp.MustCompile(`/\*!\d+`)
	reExecImmediate = regexp.MustCompile("(?i)\\bexecute\\s+immediate\\s+['\"`]")
	reMatchAgainst  = regexp.MustCompile(`(?i)\bmatch\s*\([^)\n]{0,80}\)\s*against\s*\(`)
	reCreateRoutine = regexp.MustCompile(`(?i)\bcreate\s+(?:function|procedure)\s+[A-Za-z_]\w*\s*\(`)
	reDeclare       = regexp.MustCompile(`(?i)\bdeclare\s+[@#][A-Za-z_]\w*`)
	rePgCast        = regexp.MustCompile(`(?i)::(?:bigint|bool|boolean|double|int|integer|numeric|oid|real|smallint|text)\b`)
	reJSONExtract   = regexp.MustCompile(`(?i)\bjson_extract\s*\(`)
	reScientific    = regexp.MustCompile(`(?i)\b1\.e(?:\(|\.[A-Za-z0-9_$])`)
	reJndi          = regexp.MustCompile(`(?i)\$\{jndi:(?:ldap|rmi|dns|nis|iiop):`)
	rePhpWrapper    = regexp.MustCompile(`(?i)(?:php|phar|expect|zip|data|glob)://`)
	rePhpTag        = regexp.MustCompile(`(?i)<\?php|<\?=`)
	reNullEncoded   = regexp.MustCompile(`(?i)%00`)
)

type Detector struct{}

func NewDetector() *Detector { return &Detector{} }

func (d *Detector) Detect(path, queryString string, body any, userAgent string) Attack {
	if rule := d.detectInPath(path); rule != "" {
		return rule
	}
	if rule := d.detectInQuery(queryString); rule != "" {
		return rule
	}
	for _, value := range stringValues(body) {
		if rule := detectContent(value); rule != "" {
			return rule
		}
	}
	if userAgent == "" {
		return ""
	}
	return detectScanner(userAgent)
}

func (d *Detector) detectInPath(path string) Attack {
	if hasNullByte(path) {
		return AttackNullByte
	}
	decoded := decodeOnce(path)
	if containsSensitiveFile(decoded) {
		return AttackSensitiveFile
	}
	if matchesPathProbe(decoded) {
		return AttackPathProbe
	}
	return detectContent(decoded)
}

func (d *Detector) detectInQuery(queryString string) Attack {
	if queryString == "" {
		return ""
	}
	if hasNullByte(queryString) {
		return AttackNullByte
	}
	for _, value := range queryValues(queryString) {
		if containsSensitiveFile(value) {
			return AttackSensitiveFile
		}
		if rule := detectContent(value); rule != "" {
			return rule
		}
	}
	return ""
}

func detectContent(value string) Attack {
	if rule := detectXSS(value); rule != "" {
		return rule
	}
	if rule := detectSQLi(value); rule != "" {
		return rule
	}
	return detectOther(value)
}

func detectXSS(value string) Attack {
	if reXSSScript.MatchString(value) {
		return AttackXSSScript
	}
	if reXSSTag.MatchString(value) {
		return AttackXSSTag
	}
	if reXSSHandler.MatchString(value) {
		return AttackXSSHandler
	}
	if isJavascriptCall(value) {
		return AttackXSSJavascript
	}
	return ""
}

func detectSQLi(value string) Attack {
	if reUnion.MatchString(value) {
		return AttackSqliUnion
	}
	if reInfoSchema.MatchString(value) || reCatalog.MatchString(value) || reInfoFunc.MatchString(value) {
		return AttackSqliInfo
	}
	if reBenchmark.MatchString(value) || rePgSleep.MatchString(value) || reWaitfor.MatchString(value) || reSleepArg.MatchString(value) || reSelectSleep.MatchString(value) {
		return AttackSqliTime
	}
	if reOutfile.MatchString(value) || reDumpfile.MatchString(value) || reLoadFile.MatchString(value) {
		return AttackSqliFile
	}
	if reCmdshell.MatchString(value) || reIifExec.MatchString(value) {
		return AttackSqliCmdshell
	}
	if reTautology.MatchString(value) {
		return AttackSqliTautology
	}
	if isSQLStatement(value) {
		return AttackSqliStatement
	}
	return ""
}

func isSQLStatement(value string) bool {
	return reSelectFrom.MatchString(value) ||
		reStacked.MatchString(value) ||
		reDropTable.MatchString(value) ||
		reMysqlComment.MatchString(value) ||
		reExecImmediate.MatchString(value) ||
		reMatchAgainst.MatchString(value) ||
		reCreateRoutine.MatchString(value) ||
		reDeclare.MatchString(value) ||
		rePgCast.MatchString(value) ||
		reJSONExtract.MatchString(value) ||
		reScientific.MatchString(value)
}

func detectOther(value string) Attack {
	if reJndi.MatchString(value) {
		return AttackJndi
	}
	if rePhpWrapper.MatchString(value) {
		return AttackPhpWrapper
	}
	if rePhpTag.MatchString(value) {
		return AttackPhpTag
	}
	return ""
}

func isJavascriptCall(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	first := trimmed[0]
	last := trimmed[len(trimmed)-1]
	if len(trimmed) >= 2 && ((first == '"' && last == '"') || (first == '\'' && last == '\'')) {
		trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	}
	return reJsCall.MatchString(trimmed)
}

func detectScanner(userAgent string) Attack {
	lower := strings.ToLower(userAgent)
	for _, scanner := range scannerUserAgents {
		if strings.Contains(lower, scanner) {
			return AttackScannerUA
		}
	}
	return ""
}

func hasNullByte(value string) bool {
	if strings.Contains(value, "\x00") || reNullEncoded.MatchString(value) {
		return true
	}
	if !strings.Contains(value, "%") {
		return false
	}
	return strings.Contains(decodeOnce(value), "\x00")
}

func containsSensitiveFile(value string) bool {
	lower := strings.ToLower(value)
	for _, file := range sensitiveFiles {
		if strings.Contains(lower, file) {
			return true
		}
	}
	return false
}

func matchesPathProbe(path string) bool {
	raw := strings.Split("/"+strings.TrimLeft(path, "/"), "/")
	segments := make([]string, 0, len(raw))
	for _, segment := range raw {
		if segment == "" {
			continue
		}
		segments = append(segments, strings.ToLower(segment))
	}
	for _, segment := range segments {
		for _, probe := range pathProbeSegments {
			if segment == probe {
				return true
			}
		}
	}
	for i := 0; i < len(segments)-1; i++ {
		if segments[i] == "vendor" && segments[i+1] == "phpunit" {
			return true
		}
	}
	return false
}

func decodeOnce(value string) string {
	if !strings.Contains(value, "%") {
		return value
	}
	return unescapeOnce(value)
}

func queryValues(queryString string) []string {
	parsed := map[string]any{}
	for _, part := range strings.Split(queryString, "&") {
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			val = ""
		}
		assignQuery(parsed, queryUnescape(key), queryUnescape(val))
	}
	return stringValues(parsed)
}

func assignQuery(parsed map[string]any, key, val string) {
	if key == "" {
		return
	}
	name, rest, nested := strings.Cut(key, "[")
	if !nested {
		parsed[name] = val
		return
	}
	rest = strings.TrimSuffix(rest, "]")
	if rest == "" {
		items, _ := parsed[name].([]any)
		parsed[name] = append(items, val)
		return
	}
	child, _ := parsed[name].(map[string]any)
	if child == nil {
		child = map[string]any{}
	}
	child[rest] = val
	parsed[name] = child
}

func queryUnescape(value string) string {
	return unescapeOnce(strings.ReplaceAll(value, "+", " "))
}

func unescapeOnce(value string) string {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return value
	}
	return decoded
}

func stringValues(value any) []string {
	var values []string
	collectStrings(value, &values)
	return values
}

func collectStrings(value any, values *[]string) {
	switch typed := value.(type) {
	case string:
		*values = append(*values, typed)
	case map[string]any:
		for _, item := range typed {
			collectStrings(item, values)
		}
	case map[string]string:
		for _, item := range typed {
			*values = append(*values, item)
		}
	case map[string][]string:
		for _, items := range typed {
			*values = append(*values, items...)
		}
	case []any:
		for _, item := range typed {
			collectStrings(item, values)
		}
	case []string:
		*values = append(*values, typed...)
	}
}

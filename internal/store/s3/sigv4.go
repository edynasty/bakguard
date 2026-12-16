package s3store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// UnsignedPayload disables payload hashing for streaming S3 uploads.
	UnsignedPayload = "UNSIGNED-PAYLOAD"
	// EmptyPayloadSHA256 is the hex SHA-256 digest of an empty request body.
	EmptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	sigV4Algorithm = "AWS4-HMAC-SHA256"
	aws4Request    = "aws4_request"
)

// Credentials holds AWS-compatible access credentials for SigV4 signing.
type Credentials struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
}

// SignRequest signs req in place using AWS Signature Version 4 (HMAC-SHA256).
// If payloadHash is empty, EmptyPayloadSHA256 is used for empty bodies and
// UnsignedPayload is used otherwise.
func SignRequest(req *http.Request, creds Credentials, region, service string, now time.Time, payloadHash string) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("s3 sigv4: request and URL are required")
	}
	if creds.AccessKey == "" || creds.SecretKey == "" {
		return fmt.Errorf("s3 sigv4: access key and secret key are required")
	}
	if region == "" || service == "" {
		return fmt.Errorf("s3 sigv4: region and service are required")
	}

	utcNow := now.UTC()
	amzDate := utcNow.Format("20060102T150405Z")
	dateStamp := utcNow.Format("20060102")

	if payloadHash == "" {
		if req.Body == nil || req.Body == http.NoBody || req.ContentLength == 0 {
			payloadHash = EmptyPayloadSHA256
		} else {
			payloadHash = UnsignedPayload
		}
	}

	req.Header.Set("X-Amz-Date", amzDate)
	if creds.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.SessionToken)
	}
	if service == "s3" {
		req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	}

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	canonicalURI := canonicalRequestURI(req.URL)
	if req.URL.RawPath == "" && canonicalURI != req.URL.EscapedPath() {
		req.URL.RawPath = canonicalURI
	}
	canonicalQuery, err := canonicalQueryString(req.URL.RawQuery)
	if err != nil {
		return err
	}
	canonicalHeaders, signedHeaders := canonicalizeHeaders(host, req.Header)

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := strings.Join([]string{dateStamp, region, service, aws4Request}, "/")
	stringToSign := strings.Join([]string{
		sigV4Algorithm,
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	signingKey := deriveSigningKey(creds.SecretKey, dateStamp, region, service)
	signature := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))

	authHeader := fmt.Sprintf(
		"%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		sigV4Algorithm,
		creds.AccessKey,
		credentialScope,
		signedHeaders,
		signature,
	)
	req.Header.Set("Authorization", authHeader)
	return nil
}

func canonicalRequestURI(u *url.URL) string {
	p := u.Path
	if p == "" {
		return "/"
	}
	encoded := awsURIEncode(p, false)
	if !strings.HasPrefix(encoded, "/") {
		return "/" + encoded
	}
	return encoded
}

func canonicalQueryString(rawQuery string) (string, error) {
	if rawQuery == "" {
		return "", nil
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", fmt.Errorf("s3 sigv4: parse query: %w", err)
	}
	type qp struct {
		k string
		v string
	}
	pairs := make([]qp, 0, len(values))
	for k, vs := range values {
		ek := awsURIEncode(k, true)
		if len(vs) == 0 {
			pairs = append(pairs, qp{k: ek, v: ""})
			continue
		}
		for _, v := range vs {
			pairs = append(pairs, qp{k: ek, v: awsURIEncode(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&"), nil
}

func canonicalizeHeaders(host string, hdr http.Header) (string, string) {
	merged := make(map[string][]string, len(hdr)+1)
	merged["host"] = []string{collapseSpaces(host)}

	for k, vals := range hdr {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || lk == "authorization" {
			continue
		}
		cleaned := make([]string, 0, len(vals))
		for _, v := range vals {
			cleaned = append(cleaned, collapseSpaces(v))
		}
		merged[lk] = append(merged[lk], cleaned...)
	}

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(':')
		b.WriteString(strings.Join(merged[k], ","))
		b.WriteByte('\n')
	}
	return b.String(), strings.Join(keys, ";")
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func awsURIEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAWSUnreserved(c) || (c == '/' && !encodeSlash) {
			b.WriteByte(c)
			continue
		}
		const hexUpper = "0123456789ABCDEF"
		b.WriteByte('%')
		b.WriteByte(hexUpper[c>>4])
		b.WriteByte(hexUpper[c&0x0F])
	}
	return b.String()
}

func isAWSUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

func deriveSigningKey(secretKey, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte(aws4Request))
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

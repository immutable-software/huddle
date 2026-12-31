package kube

import (
	"strings"
	"testing"
)

// TestPodCarriesLaunchNameAnnotations pins the four name annotations kubectl
// reads (IMM-3733): the project name, the organization slug, the session title
// (cut to 200 characters) and the owner.
func TestPodCarriesLaunchNameAnnotations(t *testing.T) {
	d, _, _ := newDriver(t)
	s := spec()
	s.ProjectName = "Huddle dev"
	s.OrgSlug = "immutable-software"
	s.SessionTitle = strings.Repeat("t", 250)
	s.Owner = "Andrew Myhre"
	pod := d.Pod(launch, s, dial())
	want := map[string]string{
		ProjectNameAnnotation:  "Huddle dev",
		OrganizationAnnotation: "immutable-software",
		SessionTitleAnnotation: strings.Repeat("t", 200),
		OwnerAnnotation:        "Andrew Myhre",
		LaunchIDAnnotation:     launch,
	}
	for k, v := range want {
		if got := pod.Annotations[k]; got != v {
			t.Errorf("annotation %s = %q, want %q", k, got, v)
		}
	}
	// The label that holds the API's boot id is not the owner annotation.
	if _, ok := pod.Labels[OwnerLabel]; ok && pod.Labels[OwnerLabel] == "Andrew Myhre" {
		t.Errorf("owner name leaked into label %s", OwnerLabel)
	}
}

// TestPodNameAnnotationsAreEmptyWhenUnset: a launch with no names still
// carries the keys, empty, so kubectl columns line up.
func TestPodNameAnnotationsAreEmptyWhenUnset(t *testing.T) {
	d, _, _ := newDriver(t)
	pod := d.Pod(launch, spec(), dial())
	for _, k := range []string{ProjectNameAnnotation, OrganizationAnnotation, SessionTitleAnnotation, OwnerAnnotation} {
		if v, ok := pod.Annotations[k]; !ok || v != "" {
			t.Errorf("annotation %s = %q, present %v; want empty and present", k, v, ok)
		}
	}
}

// TestAnnotationTextIsPrintable: control characters, line breaks and format
// characters become single spaces, runs collapse, the ends are trimmed and the
// length counts characters, not bytes.
func TestAnnotationTextIsPrintable(t *testing.T) {
	cases := []struct {
		name, in, want string
		limit          int
	}{
		{"plain", "Huddle dev", "Huddle dev", 200},
		{"newline and tab", "line one\nline two\tthree", "line one line two three", 200},
		{"runs and ends", "  a \r\n\x00 b   ", "a b", 200},
		{"zero width joiner", "a‍b", "a b", 200},
		{"bidi override", "x‮y", "x y", 200},
		{"unicode kept", "café 日本語", "café 日本語", 200},
		{"cut by characters", "日本語日本語", "日本語", 3},
		{"cut then trimmed", "ab  cd", "ab", 3},
		{"empty", "", "", 200},
		{"only controls", "\n\t\x1b", "", 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := annotationText(c.in, c.limit); got != c.want {
				t.Errorf("annotationText(%q, %d) = %q, want %q", c.in, c.limit, got, c.want)
			}
		})
	}
}

// TestNameAnnotationsAreSanitised: a hostile title reaches the pod as one
// printable line of at most 200 characters.
func TestNameAnnotationsAreSanitised(t *testing.T) {
	d, _, _ := newDriver(t)
	s := spec()
	s.SessionTitle = "first\nsecond\x00" + strings.Repeat("é", 400)
	s.Owner = "\tme@example.com\r\n"
	pod := d.Pod(launch, s, dial())
	title := pod.Annotations[SessionTitleAnnotation]
	if strings.ContainsAny(title, "\n\r\x00") {
		t.Errorf("title holds a control character: %q", title)
	}
	if n := len([]rune(title)); n != 200 {
		t.Errorf("title is %d characters, want 200", n)
	}
	if got := pod.Annotations[OwnerAnnotation]; got != "me@example.com" {
		t.Errorf("owner = %q", got)
	}
}

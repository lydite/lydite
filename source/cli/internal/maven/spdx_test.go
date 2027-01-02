package maven

import (
	"strings"
	"testing"

	"lydite/lydite/internal/licence"
)

func expression(licences ...Licence) (string, error) {
	return Declared{Licences: licences}.Expression()
}

func wantExpression(t *testing.T, want string, licences ...Licence) {
	t.Helper()
	got, err := expression(licences...)
	if err != nil || got != want {
		t.Errorf("Expression(%q) = %q, %v, want %q", licences, got, err, want)
	}
}

// Every listed string reads as its own licence, and every answer is one the
// policy can evaluate.
func TestExpressionReadsEveryKnownNameAndURL(t *testing.T) {
	for _, k := range knownLicences {
		for _, name := range k.names {
			wantExpression(t, k.id, Licence{Name: name})
		}
		for _, address := range k.urls {
			wantExpression(t, k.id, Licence{URL: "https://" + address})
		}
		policy := licence.NewPolicy([]string{k.id})
		if got := policy.Evaluate(licence.Dependency{Licence: k.id}); got != licence.Conforms {
			t.Errorf("%s evaluates as %q under an allow-list of itself", k.id, got)
		}
	}
}

func TestExpressionReadsWhatPOMsDeclare(t *testing.T) {
	for _, c := range []struct{ name, url, want string }{
		{"The Apache Software License, Version 2.0", "http://www.apache.org/licenses/LICENSE-2.0.txt", "Apache-2.0"},
		{"The MIT License", "https://jsoup.org/license", "MIT"},
		{"Simplified BSD License", "http://www.opensource.org/licenses/bsd-license", "BSD-2-Clause"},
		{"BSD-3-Clause", "https://www.eclipse.org/org/documents/edl-v10.php", "BSD-3-Clause"},
		{"EDL 1.0", "http://www.eclipse.org/org/documents/edl-v10.php", "BSD-3-Clause"},
		{"Eclipse Public License 1.0", "http://www.eclipse.org/legal/epl-v10.html", "EPL-1.0"},
		{"Eclipse Public License - v 2.0", "https://www.eclipse.org/org/documents/epl-2.0/EPL-2.0.txt", "EPL-2.0"},
		{"LGPL-2.1-only", "https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html", "LGPL-2.1-only"},
		{"LGPL-2.1-or-later", "https://www.gnu.org/licenses/old-licenses/lgpl-2.1", "LGPL-2.1-or-later"},
		{"GNU Library General Public License v2.1 or later", "https://www.opensource.org/licenses/LGPL-2.1", "LGPL-2.1-or-later"},
		{"Mozilla Public License, Version 2.0", "http://www.mozilla.org/MPL/2.0/index.txt", "MPL-2.0"},
		{"Public Domain, per Creative Commons CC0", "http://creativecommons.org/publicdomain/zero/1.0/", "CC0-1.0"},
		{"GNU General Public License, version 2, with the Classpath Exception", "https://github.com/google/desugar_jdk_libs/blob/master/LICENSE", gpl2Classpath},
		{"Android Software Development Kit License", "https://developer.android.com/studio/terms.html", androidSDK},
		{"MIT-0", "https://spdx.org/licenses/MIT-0.html", "MIT-0"},
	} {
		wantExpression(t, c.want, Licence{Name: c.name, URL: c.url})
	}
}

func TestExpressionNormalisesNamesAndURLs(t *testing.T) {
	for _, name := range []string{"apache license, version 2.0", "  Apache \n\t License,  Version 2.0 "} {
		wantExpression(t, "Apache-2.0", Licence{Name: name})
	}
	for _, address := range []string{
		"http://apache.org/licenses/LICENSE-2.0",
		"apache.org/licenses/LICENSE-2.0",
		"HTTPS://WWW.Apache.ORG/licenses/LICENSE-2.0",
		" https://www.apache.org/licenses/LICENSE-2.0/ ",
		"https://www.apache.org/licenses/LICENSE-2.0.txt",
		"https://www.apache.org/licenses/LICENSE-2.0.html",
		"https://www.apache.org/licenses/LICENSE-2.0.php",
		"https://www.apache.org/licenses/LICENSE-2.0.TXT/",
	} {
		wantExpression(t, "Apache-2.0", Licence{URL: address})
	}
}

func TestExpressionOffersSeveralLicencesAsAChoice(t *testing.T) {
	apache := Licence{Name: "Apache-2.0"}
	mitLicence := Licence{Name: "The MIT License"}
	wantExpression(t, "Apache-2.0 OR MIT", mitLicence, apache, mitLicence)
	wantExpression(t, "Apache-2.0 OR "+gpl2Classpath, Licence{Name: "GPL2 w/ CPE"}, apache)

	d := licence.Dependency{Licence: "Apache-2.0 OR " + gpl2Classpath}
	if got := licence.NewPolicy([]string{gpl2Classpath}).Evaluate(d); got != licence.Conforms {
		t.Errorf("%q evaluates as %q", d.Licence, got)
	}
}

func TestExpressionRefusesWhatItCannotRead(t *testing.T) {
	apache := Licence{Name: "Apache-2.0"}
	for name, c := range map[string]struct {
		licences []Licence
		reason   string
	}{
		"none":                  {nil, "no licence"},
		"disagreeing":           {[]Licence{{Name: "MIT", URL: "https://www.apache.org/licenses/LICENSE-2.0"}}, "is Apache-2.0"},
		"another version":       {[]Licence{{Name: "LGPL-3.0-or-later", URL: "https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html"}}, "is LGPL-2.1-only"},
		"unknown":               {[]Licence{{Name: "Bouncy Castle Licence", URL: "https://www.bouncycastle.org/licence.html"}}, "Bouncy Castle"},
		"terms added to a name": {[]Licence{{Name: "Apache License 2.0 with Commons Clause", URL: "https://www.apache.org/licenses/LICENSE-2.0"}}, "Commons Clause"},
		"ambiguous":             {[]Licence{{Name: "BSD License", URL: "http://www.opensource.org/licenses/bsd-license.php"}}, "unrecognised"},
		"id in another case":    {[]Licence{{Name: "isc"}}, "unrecognised"},
		"expression as name":    {[]Licence{{Name: "ISC OR Zlib"}}, "unrecognised"},
		"URL path in a case":    {[]Licence{{URL: "https://www.apache.org/licenses/license-2.0"}}, "unrecognised"},
		"one unknown of two":    {[]Licence{apache, {Name: "CDDL + GPLv2 with classpath exception"}}, "CDDL"},
		"neither name nor URL":  {[]Licence{{}}, "unrecognised"},
	} {
		got, err := expression(c.licences...)
		if got != "" || err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: Expression = %q, %v, want an error naming %q", name, got, err, c.reason)
		}
	}
}

// A caller that reads the id beside an error would take it for a licence, so an
// unreadable entry answers none.
func TestAnUnreadableEntryHasNoID(t *testing.T) {
	for name, l := range map[string]Licence{
		"unrecognised":               {Name: "Nobody's Licence"},
		"name and URL that disagree": {Name: "MIT", URL: "https://www.apache.org/licenses/LICENSE-2.0"},
	} {
		if id, err := l.id(); err == nil || id != "" {
			t.Errorf("%s: id() = %q, %v, want an error and no id", name, id, err)
		}
	}
}

// An address that is nothing but an ending names no page, as its empty key says.
func TestAnEndingAloneIsNoAddress(t *testing.T) {
	if got := urlKey(".txt"); got != "" {
		t.Errorf("urlKey(\".txt\") = %q, want empty", got)
	}
}

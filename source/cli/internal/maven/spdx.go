package maven

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/github/go-spdx/v2/spdxexp/spdxlicenses"

	"lydite/lydite/internal/licence"
)

const (
	gpl2Classpath = "GPL-2.0-only WITH Classpath-exception-2.0"
	androidSDK    = "LicenseRef-Android-SDK"
)

// knownLicences is the names and URLs POMs declare each licence by. A URL is
// listed without its scheme, `www.`, trailing slash or `.txt`, `.html` or
// `.php` ending, and its path's case counts.
//
// A string that fits more than one licence, such as "BSD License" or a URL of
// whatever GPL version is latest, is not listed: reading it would be a guess.
var knownLicences = []struct {
	id          string
	names, urls []string
}{
	{"Apache-2.0", []string{
		"Apache-2.0",
		"Apache 2",
		"Apache 2.0",
		"Apache 2.0 License",
		"Apache License 2.0",
		"Apache License, 2.0",
		"Apache License, Version 2.0",
		"Apache License Version 2.0",
		"Apache License v2.0",
		"Apache License, v2.0",
		"Apache Software License - Version 2.0",
		"The Apache License, Version 2.0",
		"The Apache Software License, Version 2.0",
	}, []string{
		"apache.org/licenses/LICENSE-2.0",
		"opensource.org/licenses/Apache-2.0",
		"opensource.org/license/apache-2-0",
	}},
	{"MIT", []string{
		"MIT",
		"MIT License",
		"The MIT License",
		"The MIT License (MIT)",
	}, []string{
		"opensource.org/licenses/MIT",
		"opensource.org/licenses/mit-license",
		"opensource.org/license/mit",
	}},
	{"BSD-2-Clause", []string{
		"BSD-2-Clause",
		"BSD 2-Clause License",
		"The BSD 2-Clause License",
		"Simplified BSD License",
	}, []string{
		"opensource.org/licenses/BSD-2-Clause",
		"opensource.org/license/bsd-2-clause",
	}},
	{"BSD-3-Clause", []string{
		"BSD-3-Clause",
		"BSD 3-Clause",
		"BSD 3-Clause License",
		"The BSD 3-Clause License",
		"New BSD License",
		"Revised BSD",
		"EDL 1.0",
		"Eclipse Distribution License - v 1.0",
		"Eclipse Distribution License v. 1.0",
	}, []string{
		"opensource.org/licenses/BSD-3-Clause",
		"opensource.org/license/bsd-3-clause",
		"eclipse.org/org/documents/edl-v10",
	}},
	{"EPL-1.0", []string{
		"EPL-1.0",
		"EPL 1.0",
		"Eclipse Public License 1.0",
		"Eclipse Public License - v 1.0",
		"Eclipse Public License, Version 1.0",
	}, []string{
		"eclipse.org/legal/epl-v10",
		"opensource.org/licenses/eclipse-1.0",
		"opensource.org/licenses/EPL-1.0",
	}},
	{"EPL-2.0", []string{
		"EPL-2.0",
		"EPL 2.0",
		"Eclipse Public License 2.0",
		"Eclipse Public License v2.0",
		"Eclipse Public License v. 2.0",
		"Eclipse Public License - v 2.0",
		"Eclipse Public License, Version 2.0",
	}, []string{
		"eclipse.org/legal/epl-2.0",
		"eclipse.org/legal/epl-v20",
		"eclipse.org/org/documents/epl-2.0/EPL-2.0",
		"opensource.org/licenses/EPL-2.0",
	}},
	{"LGPL-2.1-only", []string{
		"LGPL-2.1",
		"LGPL 2.1",
		"GNU Lesser General Public License v2.1",
		"GNU Lesser General Public License, Version 2.1",
		"GNU Lesser General Public License version 2.1",
	}, []string{
		"gnu.org/licenses/old-licenses/lgpl-2.1",
		"gnu.org/licenses/lgpl-2.1",
		"opensource.org/licenses/LGPL-2.1",
	}},
	{"LGPL-2.1-or-later", []string{
		"GNU Library General Public License v2.1 or later",
		"GNU Lesser General Public License v2.1 or later",
	}, nil},
	{"LGPL-3.0-only", []string{
		"LGPL-3.0",
		"LGPL 3.0",
		"GNU Lesser General Public License v3.0",
		"GNU Lesser General Public License, Version 3",
		"GNU Lesser General Public License, Version 3.0",
	}, []string{
		"gnu.org/licenses/lgpl-3.0",
		"opensource.org/licenses/LGPL-3.0",
	}},
	{"MPL-2.0", []string{
		"MPL-2.0",
		"MPL 2.0",
		"Mozilla Public License 2.0",
		"Mozilla Public License, Version 2.0",
	}, []string{
		"mozilla.org/MPL/2.0",
		"mozilla.org/en-US/MPL/2.0",
		"mozilla.org/MPL/2.0/index",
		"opensource.org/licenses/MPL-2.0",
	}},
	{"CC0-1.0", []string{
		"CC0-1.0",
		"CC0",
		"CC0 1.0 Universal",
		"Public Domain, per Creative Commons CC0",
	}, []string{
		"creativecommons.org/publicdomain/zero/1.0",
		"creativecommons.org/publicdomain/zero/1.0/legalcode",
	}},
	{gpl2Classpath, []string{
		gpl2Classpath,
		"GPL-2.0-with-classpath-exception",
		"GPL2 w/ CPE",
		"GNU General Public License, version 2, with the Classpath Exception",
		"GNU General Public License (GPL), version 2, with the Classpath exception",
	}, []string{
		"openjdk.java.net/legal/gplv2+ce",
		"openjdk.org/legal/gplv2+ce",
		"gnu.org/software/classpath/license",
	}},
	{androidSDK, []string{
		"Android Software Development Kit License",
	}, []string{
		"developer.android.com/studio/terms",
		"developer.android.com/sdk/terms",
	}},
}

// byName and byURL are knownLicences keyed by what nameKey and urlKey answer.
var byName, byURL = func() (names, urls map[string]string) {
	names, urls = map[string]string{}, map[string]string{}
	for _, k := range knownLicences {
		for _, n := range k.names {
			names[nameKey(n)] = k.id
		}
		for _, u := range k.urls {
			urls[urlKey(u)] = k.id
		}
	}
	return names, urls
}()

func nameKey(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

var urlPrefix = regexp.MustCompile(`^(?i:[a-z][a-z0-9+.-]*://)?(?i:www\.)?`)

func urlKey(address string) string {
	address = urlPrefix.ReplaceAllString(strings.TrimSpace(address), "")
	address = strings.TrimSuffix(address, "/")
	for _, ending := range []string{".txt", ".html", ".php"} {
		if cut := len(address) - len(ending); cut >= 0 && strings.EqualFold(address[cut:], ending) {
			address = address[:cut]
			break
		}
	}
	host, path, slash := strings.Cut(address, "/")
	if slash {
		path = "/" + path
	}
	return strings.ToLower(host) + path
}

// Expression is the SPDX expression the declared licences are read as: several
// are a choice between them, as licence.Expression spells it.
//
// An entry is read from its name, and from its URL alone only where the name is
// blank: a name the table does not know can add terms to the licence its URL
// points at.
//
// An error means the licences are unreadable, and says why: any one entry that
// cannot be read so, or whose name and URL identify different licences, makes
// the whole declaration unreadable. The error quotes the publisher's own text,
// so a caller sanitises it before displaying it.
func (d Declared) Expression() (string, error) {
	if len(d.Licences) == 0 {
		return "", errors.New("no licence is declared")
	}
	ids := make([]string, len(d.Licences))
	for i, l := range d.Licences {
		id, err := l.id()
		if err != nil {
			return "", err
		}
		ids[i] = id
	}
	return licence.Expression(ids), nil
}

func (l Licence) id() (string, error) {
	name, named := byName[nameKey(l.Name)]
	if !named {
		// An SPDX id stands for itself, spelled exactly.
		name = strings.TrimSpace(l.Name)
		named = slices.Contains(spdxlicenses.GetLicenses(), name)
	}
	address, addressed := byURL[urlKey(l.URL)]
	switch {
	case named && addressed:
		// A licence's text is the same under "only" and "or later", so the URL
		// of one does not contradict a name saying the other.
		if name != address && strings.TrimSuffix(name, "-or-later")+"-only" != address {
			return "", fmt.Errorf("licence name %q is %s and URL %q is %s", l.Name, name, l.URL, address)
		}
		return name, nil
	case named:
		return name, nil
	case addressed && strings.TrimSpace(l.Name) == "":
		return address, nil
	}
	return "", fmt.Errorf("unrecognised licence: name %q, URL %q", l.Name, l.URL)
}

package recovery

import "testing"

func TestAdmissionMatrix(t *testing.T) {
	dev := Admission{DevRoot: true}
	installed := Admission{InstalledRoot: true}
	for name, c := range map[string]struct {
		a    Admission
		want bool
	}{
		"ordinary":                                 {Admission{}, true},
		"ordinary with mutations":                  {Admission{Mutations: 2}, true},
		"ordinary interrupted":                     {Admission{Interrupted: true}, true},
		"ordinary preserved records":               {Admission{Preserved: 1}, false},
		"ordinary cold restart":                    {Admission{ColdRestart: true}, false},
		"unacknowledged Dev":                       {Admission{UnacknowledgedDev: true, DevRoot: true}, true},
		"unacknowledged Dev outside Dev":           {Admission{UnacknowledgedDev: true}, false},
		"unacknowledged Dev interrupted":           {Admission{UnacknowledgedDev: true, Interrupted: true, DevRoot: true}, false},
		"installed empty":                          {Admission{InstalledEmpty: true, InstalledRoot: true}, true},
		"installed empty outside installed":        {Admission{InstalledEmpty: true, DevRoot: true}, false},
		"installed empty with mutations":           {Admission{InstalledEmpty: true, InstalledRoot: true, Mutations: 1}, false},
		"installed empty interrupted":              {Admission{InstalledEmpty: true, InstalledRoot: true, Interrupted: true}, false},
		"installed empty unacknowledged":           {Admission{InstalledEmpty: true, InstalledRoot: true, UnacknowledgedDev: true}, false},
		"installed empty cold restart":             {Admission{InstalledEmpty: true, InstalledRoot: true, ColdRestart: true}, false},
		"installed preserved":                      {Admission{InstalledPreserved: true, InstalledRoot: true, Preserved: 1}, true},
		"installed preserved cold restart":         {Admission{InstalledPreserved: true, InstalledRoot: true, Preserved: 1, ColdRestart: true}, true},
		"installed preserved without records":      {Admission{InstalledPreserved: true, InstalledRoot: true}, false},
		"installed preserved outside installed":    {Admission{InstalledPreserved: true, DevRoot: true, Preserved: 1}, false},
		"installed preserved and empty":            {Admission{InstalledPreserved: true, InstalledEmpty: true, InstalledRoot: true, Preserved: 1}, false},
		"installed preserved unacknowledged":       {Admission{InstalledPreserved: true, UnacknowledgedDev: true, InstalledRoot: true, Preserved: 1}, false},
		"installed preserved interrupted":          {Admission{InstalledPreserved: true, Interrupted: true, InstalledRoot: true, Preserved: 1}, false},
		"installed preserved with mutations":       {Admission{InstalledPreserved: true, InstalledRoot: true, Preserved: 1, Mutations: 1}, false},
		"roots alone admit an ordinary selection":  {dev, true},
		"installed root admits ordinary selection": {installed, true},
	} {
		if got := c.a.Admitted(); got != c.want {
			t.Errorf("%s: Admitted() = %v, want %v", name, got, c.want)
		}
	}
}

func TestPreparationMode(t *testing.T) {
	for name, c := range map[string]struct {
		a         Admission
		installed bool
		want      bool
	}{
		"Dev ordinary":                 {Admission{Mutations: 2}, false, true},
		"Dev interrupted":              {Admission{Interrupted: true}, false, true},
		"Dev unacknowledged":           {Admission{UnacknowledgedDev: true}, false, true},
		"Dev carrying installed empty": {Admission{InstalledEmpty: true}, false, false},
		"Dev carrying preserved":       {Admission{InstalledPreserved: true}, false, false},
		"installed empty":              {Admission{InstalledEmpty: true}, true, true},
		"installed preserved":          {Admission{InstalledPreserved: true}, true, true},
		"installed without a mode":     {Admission{}, true, false},
		"installed with both modes":    {Admission{InstalledEmpty: true, InstalledPreserved: true}, true, false},
		"installed unacknowledged":     {Admission{InstalledEmpty: true, UnacknowledgedDev: true}, true, false},
		"installed interrupted":        {Admission{InstalledEmpty: true, Interrupted: true}, true, false},
		"installed with mutations":     {Admission{InstalledPreserved: true, Mutations: 1}, true, false},
	} {
		if got := c.a.Prepares(c.installed); got != c.want {
			t.Errorf("%s: Prepares(%v) = %v, want %v", name, c.installed, got, c.want)
		}
	}
}

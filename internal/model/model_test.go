package model

import "testing"

func TestCheckDefaults(t *testing.T) {
	c := Check{}
	c.Defaults()

	if c.IntervalSeconds != 60 || c.TimeoutSeconds != 10 || c.ExpectedStatus != 200 {
		t.Errorf("defaults = %d/%d/%d, want 60/10/200",
			c.IntervalSeconds, c.TimeoutSeconds, c.ExpectedStatus)
	}

	c = Check{IntervalSeconds: 5, TimeoutSeconds: 2, ExpectedStatus: 404}
	c.Defaults()
	if c.IntervalSeconds != 5 || c.TimeoutSeconds != 2 || c.ExpectedStatus != 404 {
		t.Errorf("defaults overwrote real values: %+v", c)
	}
}

func TestCheckValidate(t *testing.T) {
	valid := Check{
		Name:            "example",
		URL:             "https://example.com",
		IntervalSeconds: 60,
		TimeoutSeconds:  10,
		ExpectedStatus:  200,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid check rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Check)
	}{
		{"empty name", func(c *Check) { c.Name = "   " }},
		{"relative url", func(c *Check) { c.URL = "/path" }},
		{"wrong scheme", func(c *Check) { c.URL = "ftp://example.com" }},
		{"zero interval", func(c *Check) { c.IntervalSeconds = 0 }},
		{"negative timeout", func(c *Check) { c.TimeoutSeconds = -1 }},
		{"status too low", func(c *Check) { c.ExpectedStatus = 99 }},
		{"status too high", func(c *Check) { c.ExpectedStatus = 600 }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.mutate(&c)
			if err := c.Validate(); err == nil {
				t.Errorf("Validate() = nil, want an error")
			}
		})
	}
}

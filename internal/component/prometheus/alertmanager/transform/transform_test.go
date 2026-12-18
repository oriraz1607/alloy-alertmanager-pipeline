package transform

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/grafana/alloy/internal/component"
	alertpipeline "github.com/grafana/alloy/internal/component/common/alertmanager"
	"github.com/grafana/alloy/syntax"
)

func TestRegistrationAndConfiguration(t *testing.T) {
	registration, found := component.Get("prometheus.alertmanager.transform")
	require.True(t, found)
	require.True(t, registration.Community)

	var args Arguments
	require.NoError(t, syntax.Unmarshal([]byte("template = \"{\\\"name\\\": {{ to_json .Labels.alertname }}}\"\ncompact = true"), &args))
	require.Contains(t, args.Template, ".Labels.alertname")
	require.True(t, args.Compact)
}

func TestTemplateTransformsWholeMapsFieldsAndEscaping(t *testing.T) {
	transformer := configuredTransformer(t, `{
      "schema_version": 1,
      "event": {"name": {{ to_json .Labels.alertname }}, "priority": {{ to_json .Labels.severity }}},
      "labels": {{ to_json .Labels }},
      "annotations": {{ to_json .Annotations }},
      "message": {{ to_json .Annotations.summary }},
      "starts_at": {{ to_json .StartsAt }},
      "ends_at": {{ to_json .EndsAt }},
      "status": {{ to_json .Status }}
    }`)

	alert := testAlert()
	body, err := transformer.Transform(alert)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(body, &got))
	require.Equal(t, float64(1), got["schema_version"])
	require.Equal(t, "HighCPU", got["event"].(map[string]any)["name"])
	require.Equal(t, "critical", got["event"].(map[string]any)["priority"])
	require.Equal(t, "production", got["labels"].(map[string]any)["cluster"])
	require.Equal(t, "monitoring", got["labels"].(map[string]any)["namespace"])
	require.Equal(t, "quoted \"line\"\nשלום", got["message"])
	require.Equal(t, "runbook-value", got["annotations"].(map[string]any)["new_annotation"])
	require.Equal(t, "2026-09-07T14:00:00Z", got["starts_at"])
	require.Equal(t, "firing", got["status"])
}

func TestDifferentTemplatesAndOmittedFields(t *testing.T) {
	alert := testAlert()
	first, err := configuredTransformer(t, `{"name": {{ to_json .Labels.alertname }}}`).Transform(alert)
	require.NoError(t, err)
	second, err := configuredTransformer(t, `{"event": {"priority": {{ to_json .Labels.severity }}}}`).Transform(alert)
	require.NoError(t, err)
	require.JSONEq(t, `{"name":"HighCPU"}`, string(first))
	require.JSONEq(t, `{"event":{"priority":"critical"}}`, string(second))
	require.NotEqual(t, first, second)
}

func TestCompactJSON(t *testing.T) {
	tmpl, err := compileTemplate(`{
  "labels": {
    "severity": {{ to_json .Labels.severity }}
  },
  "message": "spaces inside strings stay here"
}`)
	require.NoError(t, err)
	transformer := &templateTransformer{id: "compact"}
	transformer.update(tmpl, true, false, "")

	body, err := transformer.Transform(testAlert())
	require.NoError(t, err)
	require.Equal(t, `{"labels":{"severity":"critical"},"message":"spaces inside strings stay here"}`, string(body))
}

func TestMissingDefaultAndRequired(t *testing.T) {
	alert := testAlert()
	body, err := configuredTransformer(t, `{"severity": {{ to_json (default "unknown" .Labels.missing) }}}`).Transform(alert)
	require.NoError(t, err)
	require.JSONEq(t, `{"severity":"unknown"}`, string(body))

	_, err = configuredTransformer(t, `{"severity": {{ to_json (required "severity is required" .Labels.missing) }}}`).Transform(alert)
	require.ErrorContains(t, err, "severity is required")
}

func TestTemplateAndRenderedJSONErrors(t *testing.T) {
	_, err := compileTemplate(`{"name": {{`)
	require.Error(t, err)
	_, err = configuredTransformer(t, `{"name": {{ to_json .Labels.alertname }}`).Transform(testAlert())
	require.ErrorContains(t, err, "not valid JSON")
}

func TestTemplateReloadChangesSubsequentOutput(t *testing.T) {
	transformer := &templateTransformer{id: "reload"}
	first, err := compileTemplate(`{"name": {{ to_json .Labels.alertname }}}`)
	require.NoError(t, err)
	transformer.update(first, false, false, "")
	body, err := transformer.Transform(testAlert())
	require.NoError(t, err)
	require.JSONEq(t, `{"name":"HighCPU"}`, string(body))

	second, err := compileTemplate(`{"priority": {{ to_json .Labels.severity }}}`)
	require.NoError(t, err)
	transformer.update(second, true, false, "")
	body, err = transformer.Transform(testAlert())
	require.NoError(t, err)
	require.Equal(t, `{"priority":"critical"}`, string(body))
}

func configuredTransformer(t *testing.T, text string) *templateTransformer {
	t.Helper()
	tmpl, err := compileTemplate(text)
	require.NoError(t, err)
	transformer := &templateTransformer{id: "test"}
	transformer.update(tmpl, false, false, "")
	return transformer
}

func testAlert() alertpipeline.Alert {
	return alertpipeline.Alert{
		Alert: model.Alert{
			Labels: model.LabelSet{
				"alertname": "HighCPU",
				"severity":  "critical",
				"instance":  "server01",
				"cluster":   "production",
				"namespace": "monitoring",
			},
			Annotations: model.LabelSet{
				"summary":        "quoted \"line\"\nשלום",
				"new_annotation": "runbook-value",
			},
			StartsAt:     time.Date(2026, 9, 7, 14, 0, 0, 0, time.UTC),
			EndsAt:       time.Date(2026, 9, 7, 15, 0, 0, 0, time.UTC),
			GeneratorURL: "https://example.test/graph",
		},
		State:             model.AlertFiring,
		SourceFingerprint: "source",
	}
}

func TestToStringBehaviorUnchanged(t *testing.T) {
	for _, template := range []string{
		`{"labels":"{{ to_string .Labels }}"}`,
		`{"labels":{{ to_json (to_string .Labels) }}}`,
		`{"labels":{{ .Labels | to_string | to_json }}}`,
	} {
		alert := testAlert()
		alert.Labels = model.LabelSet{"alertname": "test", "severity": "critical"}
		body, err := configuredTransformer(t, template).Transform(alert)
		require.NoError(t, err)
		require.Equal(t, `{"labels":"{alertname:test,severity:critical}"}`, string(body))
	}
}

func TestTrimStringHelpers(t *testing.T) {
	tests := []struct {
		name     string
		template string
		want     string
	}{
		{name: "existing prefix", template: `{{ to_json (trim_prefix "{abc}" "{") }}`, want: "abc}"},
		{name: "existing suffix", template: `{{ to_json (trim_suffix "{abc}" "}") }}`, want: "{abc"},
		{name: "missing prefix", template: `{{ to_json (trim_prefix "abc" "{") }}`, want: "abc"},
		{name: "missing suffix", template: `{{ to_json (trim_suffix "abc" "}") }}`, want: "abc"},
		{name: "empty string", template: `{{ to_json (trim_suffix (trim_prefix "" "{") "}") }}`, want: ""},
		{name: "empty prefix", template: `{{ to_json (trim_prefix "abc" "") }}`, want: "abc"},
		{name: "empty suffix", template: `{{ to_json (trim_suffix "abc" "") }}`, want: "abc"},
		{name: "internal braces", template: `{{ to_json (trim_suffix (trim_prefix "{a{b}c}" "{") "}") }}`, want: "a{b}c"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := configuredTransformer(t, tc.template).Transform(testAlert())
			require.NoError(t, err)
			var got string
			require.NoError(t, json.Unmarshal(body, &got))
			require.Equal(t, tc.want, got)
		})
	}
}

func TestTrimmedStringLabelsJSON(t *testing.T) {
	alert := testAlert()
	alert.Labels = model.LabelSet{
		"alertname": "TestAlert",
		"instance":  "server01",
		"severity":  "critical",
	}
	transformer := configuredTransformer(t, `{
  "labels": {{ to_json (trim_suffix (trim_prefix (to_string .Labels) "{") "}") }}
}`)
	transformer.compact = true
	body, err := transformer.Transform(alert)
	require.NoError(t, err)
	require.Equal(t, `{"labels":"alertname:TestAlert,instance:server01,severity:critical"}`, string(body))
	require.True(t, json.Valid(body))

	var rendered struct {
		Labels string `json:"labels"`
	}
	require.NoError(t, json.Unmarshal(body, &rendered))
	require.Equal(t, "alertname:TestAlert,instance:server01,severity:critical", rendered.Labels)
	require.NotContains(t, rendered.Labels, "{")
	require.NotContains(t, rendered.Labels, "}")
}

func TestRemoveSpecialCharacters(t *testing.T) {
	var args Arguments
	require.NoError(t, syntax.Unmarshal([]byte("template = `{\"labels\":\"{{ to_string .Labels }}\"}`\ncompact = true\nremove_special_characters = true\n"), &args))
	require.True(t, args.RemoveSpecialCharacters)
	var transformer alertpipeline.Transformer
	c, err := New(component.Options{OnStateChange: func(exports component.Exports) { transformer = exports.(Exports).Transformer }}, args)
	require.NoError(t, err)
	alert := testAlert()
	alert.Labels = model.LabelSet{"severity": "critical", "Alert_Name": "Node_Down!"}
	original := alert.Clone()
	body, err := transformer.Transform(alert)
	require.NoError(t, err)
	require.Equal(t, `{"labels":"{AlertName:NodeDown,severity:critical}"}`, string(body))
	require.Equal(t, original, alert)
	var wire map[string]string
	require.NoError(t, json.Unmarshal(body, &wire))
	decoded, err := alertpipeline.LabelsFromString(wire["labels"])
	require.NoError(t, err)
	require.Equal(t, map[string]string{"AlertName": "NodeDown", "severity": "critical"}, decoded)
	args.RemoveSpecialCharacters = false
	require.NoError(t, c.Update(args))
	body, err = transformer.Transform(alert)
	require.NoError(t, err)
	require.Equal(t, `{"labels":"{Alert_Name:Node_Down!,severity:critical}"}`, string(body))
}

func TestCleanLabels(t *testing.T) {
	labels := map[string]string{"custom_name": "a_b!@#$%^&*()-+=[]{}:;,./?\\\"'`~\n\t\x00 😀 שלום\u00a0世界\u2003e\u0301 123", "empty": "!!!"}
	cleaned, err := cleanLabels(labels, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"customname": "abשלום世界e\u0301123", "empty": ""}, cleaned)
	for _, labels := range []map[string]string{{"!!!": "x"}, {"a_b": "x", "ab": "y"}} {
		_, err := cleanLabels(labels, nil)
		require.Error(t, err)
	}
}

func TestAllowedSpecialCharactersValidation(t *testing.T) {
	t.Run("valid configurations", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			hcl  string
			want string
		}{
			{
				name: "omitted with remove false",
				hcl:  "template = `{}`\n",
			},
			{
				name: "omitted with remove true",
				hcl:  "template = `{}`\nremove_special_characters = true\n",
			},
			{
				name: "empty string with remove false",
				hcl:  "template = `{}`\nremove_special_characters = false\nallowed_special_characters = \"\"\n",
			},
			{
				name: "empty string with remove true",
				hcl:  "template = `{}`\nremove_special_characters = true\nallowed_special_characters = \"\"\n",
			},
			{
				name: "ascii allowlist",
				hcl:  "template = `{}`\nremove_special_characters = true\nallowed_special_characters = \"_-./\"\n",
				want: "_-./",
			},
			{
				name: "unicode and space allowlist",
				hcl:  "template = `{}`\nremove_special_characters = true\nallowed_special_characters = \" _—•😀\"\n",
				want: " _—•😀",
			},
			{
				name: "printable ascii boundaries",
				hcl:  "template = `{}`\nremove_special_characters = true\nallowed_special_characters = \" ~\"\n",
				want: " ~",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var args Arguments
				require.NoError(t, syntax.Unmarshal([]byte(tc.hcl), &args))
				require.Equal(t, tc.want, args.AllowedSpecialCharacters)
				require.NoError(t, args.Validate())
				_, err := New(component.Options{OnStateChange: func(component.Exports) {}}, args)
				require.NoError(t, err)
			})
		}
	})

	t.Run("non-empty allowlist with remove_special_characters false", func(t *testing.T) {
		var args Arguments
		err := syntax.Unmarshal([]byte("template = `{}`\nallowed_special_characters = \"_-\"\n"), &args)
		require.ErrorContains(t, err, "allowed_special_characters requires remove_special_characters to be true")

		args = Arguments{Template: `{}`, RemoveSpecialCharacters: false, AllowedSpecialCharacters: "_"}
		require.ErrorContains(t, args.Validate(), "allowed_special_characters requires remove_special_characters to be true")
		_, err = New(component.Options{OnStateChange: func(component.Exports) {}}, args)
		require.ErrorContains(t, err, "allowed_special_characters requires remove_special_characters to be true")
	})

	t.Run("ascii control characters rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			chars string
		}{
			{name: "nul 0x00", chars: "_\x00-"},
			{name: "tab 0x09", chars: "_\t-"},
			{name: "lf 0x0A", chars: "_\n-"},
			{name: "cr 0x0D", chars: "_\r-"},
			{name: "us 0x1F", chars: "_\x1f-"},
			{name: "del 0x7F", chars: "_\x7f-"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				args := Arguments{Template: `{}`, RemoveSpecialCharacters: true, AllowedSpecialCharacters: tc.chars}
				err := args.Validate()
				require.ErrorContains(t, err, "ASCII control character")
				_, err = New(component.Options{OnStateChange: func(component.Exports) {}}, args)
				require.ErrorContains(t, err, "ASCII control character")
			})
		}

		for _, hcl := range []string{
			"template = `{}`\nremove_special_characters = true\nallowed_special_characters = \"_\\n-\"\n",
			"template = `{}`\nremove_special_characters = true\nallowed_special_characters = \"_\\t-\"\n",
		} {
			var args Arguments
			err := syntax.Unmarshal([]byte(hcl), &args)
			require.ErrorContains(t, err, "ASCII control character")
		}
	})
}

func TestCleanLabelsWithAllowedSpecialCharacters(t *testing.T) {
	require.Nil(t, buildAllowedRunes(""))

	labels := map[string]string{
		"custom_name-1.0/v2!": "a_b-c.d/e!@#\n\t\x00 😀—• שלום\u00a0世界e\u0301 123",
		"empty":               "!!!",
	}

	cleanedNil, err := cleanLabels(labels, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"customname10v2": "abcdeשלום世界e\u0301123",
		"empty":          "",
	}, cleanedNil)

	allowedASCII := buildAllowedRunes("_-./")
	cleanedASCII, err := cleanLabels(labels, allowedASCII)
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"custom_name-1.0/v2": "a_b-c.d/eשלום世界e\u0301123",
		"empty":              "",
	}, cleanedASCII)

	allowedUnicode := buildAllowedRunes("_-./—•😀")
	cleanedUnicode, err := cleanLabels(labels, allowedUnicode)
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"custom_name-1.0/v2": "a_b-c.d/e😀—•שלום世界e\u0301123",
		"empty":              "",
	}, cleanedUnicode)

	deduped := buildAllowedRunes("__--..——")
	require.Len(t, deduped, 4)
	cleanedDeduped, err := cleanLabels(map[string]string{"a_b-c.d—e!": "x_y-z.w—!"}, deduped)
	require.NoError(t, err)
	cleanedSingle, err := cleanLabels(map[string]string{"a_b-c.d—e!": "x_y-z.w—!"}, buildAllowedRunes("_-.—"))
	require.NoError(t, err)
	require.Equal(t, cleanedSingle, cleanedDeduped)

	_, err = cleanLabels(map[string]string{"!!!": "x"}, allowedASCII)
	require.ErrorContains(t, err, "empty label name")

	_, err = cleanLabels(map[string]string{"a!b": "x", "a?b": "y"}, allowedASCII)
	require.ErrorContains(t, err, "duplicate label name")

	nonColliding, err := cleanLabels(map[string]string{"a_b": "x", "ab": "y"}, buildAllowedRunes("_"))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a_b": "x", "ab": "y"}, nonColliding)
}

func TestAllowedSpecialCharactersTransform(t *testing.T) {
	t.Run("sanitizes labels only and keeps annotations and original alert untouched", func(t *testing.T) {
		var args Arguments
		hcl := "template = `{\"labels\":{{ to_json .Labels }},\"annotations\":{{ to_json .Annotations }},\"generator\":{{ to_json .GeneratorURL }}}`\n" +
			"compact = true\n" +
			"remove_special_characters = true\n" +
			"allowed_special_characters = \"_-./\"\n"
		require.NoError(t, syntax.Unmarshal([]byte(hcl), &args))

		var transformer alertpipeline.Transformer
		_, err := New(component.Options{OnStateChange: func(exports component.Exports) { transformer = exports.(Exports).Transformer }}, args)
		require.NoError(t, err)

		alert := testAlert()
		alert.Labels = model.LabelSet{
			"alert_name":  "Node_Down-01/east.prod!",
			"pod-id.name": "web/api_01?#",
		}
		alert.Annotations = model.LabelSet{
			"summary": "disk_full! @ 95%: /var/log",
		}
		alert.GeneratorURL = "https://example.test/graph?g0.expr=up%3D%3D0!"
		original := alert.Clone()

		body, err := transformer.Transform(alert)
		require.NoError(t, err)
		require.Equal(t, original, alert)

		var got struct {
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
			Generator   string            `json:"generator"`
		}
		require.NoError(t, json.Unmarshal(body, &got))
		require.Equal(t, map[string]string{
			"alert_name":  "Node_Down-01/east.prod",
			"pod-id.name": "web/api_01",
		}, got.Labels)
		require.Equal(t, map[string]string{
			"summary": "disk_full! @ 95%: /var/log",
		}, got.Annotations)
		require.Equal(t, "https://example.test/graph?g0.expr=up%3D%3D0!", got.Generator)
	})

	t.Run("to_string percent-escapes allowlisted reserved characters", func(t *testing.T) {
		var args Arguments
		hcl := "template = `{\"labels\":{{ to_json (to_string .Labels) }}}`\n" +
			"compact = true\n" +
			"remove_special_characters = true\n" +
			"allowed_special_characters = \"_%:,{}\\\\\\\"\"\n"
		require.NoError(t, syntax.Unmarshal([]byte(hcl), &args))

		var transformer alertpipeline.Transformer
		_, err := New(component.Options{OnStateChange: func(exports component.Exports) { transformer = exports.(Exports).Transformer }}, args)
		require.NoError(t, err)

		alert := testAlert()
		alert.Labels = model.LabelSet{
			"k_1": `a%b,c:d{e}f\g"h!`,
		}
		body, err := transformer.Transform(alert)
		require.NoError(t, err)

		var wire map[string]string
		require.NoError(t, json.Unmarshal(body, &wire))
		require.Equal(t, `{k_1:a%25b%2Cc%3Ad%7Be%7Df%5Cg%22h}`, wire["labels"])

		decoded, err := alertpipeline.LabelsFromString(wire["labels"])
		require.NoError(t, err)
		require.Equal(t, map[string]string{"k_1": `a%b,c:d{e}f\g"h`}, decoded)
	})

	t.Run("to_json escapes allowlisted HTML and JSON characters", func(t *testing.T) {
		var args Arguments
		hcl := "template = `{\"labels\":{{ to_json .Labels }}}`\n" +
			"compact = true\n" +
			"remove_special_characters = true\n" +
			"allowed_special_characters = \"<>&\\\"\\\\\"\n"
		require.NoError(t, syntax.Unmarshal([]byte(hcl), &args))

		var transformer alertpipeline.Transformer
		_, err := New(component.Options{OnStateChange: func(exports component.Exports) { transformer = exports.(Exports).Transformer }}, args)
		require.NoError(t, err)

		alert := testAlert()
		alert.Labels = model.LabelSet{
			"msg": `<script>&"a\b!`,
		}
		body, err := transformer.Transform(alert)
		require.NoError(t, err)
		require.Equal(t, `{"labels":{"msg":"\u003cscript\u003e\u0026\"a\\b"}}`, string(body))

		var wire struct {
			Labels map[string]string `json:"labels"`
		}
		require.NoError(t, json.Unmarshal(body, &wire))
		require.Equal(t, map[string]string{"msg": `<script>&"a\b`}, wire.Labels)
	})

	t.Run("dynamic config reload via Update", func(t *testing.T) {
		args := Arguments{
			Template:                 `{"labels":{{ to_json .Labels }}}`,
			Compact:                  true,
			RemoveSpecialCharacters:  true,
			AllowedSpecialCharacters: "_-",
		}
		var transformer alertpipeline.Transformer
		c, err := New(component.Options{OnStateChange: func(exports component.Exports) { transformer = exports.(Exports).Transformer }}, args)
		require.NoError(t, err)

		alert := testAlert()
		alert.Labels = model.LabelSet{"k_1": "a_b-c.d!"}

		transform := func() string {
			body, err := transformer.Transform(alert)
			require.NoError(t, err)
			return string(body)
		}

		require.Equal(t, `{"labels":{"k_1":"a_b-cd"}}`, transform())

		args.AllowedSpecialCharacters = "."
		require.NoError(t, c.Update(args))
		require.Equal(t, `{"labels":{"k1":"abc.d"}}`, transform())

		args.AllowedSpecialCharacters = ""
		require.NoError(t, c.Update(args))
		require.Equal(t, `{"labels":{"k1":"abcd"}}`, transform())

		// Invalid reload keeps previous working configuration intact.
		require.Error(t, c.Update(Arguments{
			Template:                 args.Template,
			Compact:                  true,
			RemoveSpecialCharacters:  false,
			AllowedSpecialCharacters: "_",
		}))
		require.Equal(t, `{"labels":{"k1":"abcd"}}`, transform())

		require.Error(t, c.Update(Arguments{
			Template:                 args.Template,
			Compact:                  true,
			RemoveSpecialCharacters:  true,
			AllowedSpecialCharacters: "_\n",
		}))
		require.Equal(t, `{"labels":{"k1":"abcd"}}`, transform())

		args.RemoveSpecialCharacters = false
		args.AllowedSpecialCharacters = ""
		require.NoError(t, c.Update(args))
		require.Equal(t, `{"labels":{"k_1":"a_b-c.d!"}}`, transform())
	})
}

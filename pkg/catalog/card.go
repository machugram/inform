package catalog

import (
	"fmt"
	"strings"
)

// CardField is one human-readable ModelSpec detail for CLI/UI panes.
type CardField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// CardFields projects a ModelSpec into stable display rows.
// Architecture-specific zeros are omitted so dense cards stay short.
func (m ModelSpec) CardFields() []CardField {
	fields := []CardField{
		{Label: "ID", Value: m.ID},
		{Label: "Type", Value: orDash(m.ModelType)},
		{Label: "Architecture", Value: orDash(m.Architecture)},
		{Label: "Params (total)", Value: fmt.Sprintf("%.2fB", m.TotalParamsB)},
	}
	if m.ActiveParamsB > 0 && almostNeq(m.ActiveParamsB, m.TotalParamsB) {
		fields = append(fields, CardField{Label: "Params (active)", Value: fmt.Sprintf("%.2fB", m.ActiveParamsB)})
	}
	if m.SharedParamsB > 0 && m.RoutedParamsB > 0 {
		fields = append(fields,
			CardField{Label: "Params (shared)", Value: fmt.Sprintf("%.2fB", m.SharedParamsB)},
			CardField{Label: "Params (routed)", Value: fmt.Sprintf("%.2fB", m.RoutedParamsB)},
		)
	}
	fields = append(fields,
		CardField{Label: "Max context", Value: fmt.Sprintf("%d tokens", m.MaxPositionEmbeddings)},
		CardField{Label: "Layers", Value: fmt.Sprintf("%d", m.Layers)},
		CardField{Label: "Hidden / intermediate", Value: fmt.Sprintf("%d / %d", m.HiddenDim, m.IntermediateDim)},
		CardField{Label: "Attention", Value: fmt.Sprintf("Q=%d KV=%d head_dim=%d", m.QHeads, m.KVHeads, m.HeadDim)},
	)
	if m.MLALatentDim > 0 {
		fields = append(fields, CardField{
			Label: "MLA",
			Value: fmt.Sprintf("latent=%d rope=%d", m.MLALatentDim, m.MLARopeDim),
		})
	}
	if m.NumExperts > 1 {
		fields = append(fields, CardField{
			Label: "MoE",
			Value: fmt.Sprintf("experts=%d top_k=%d moe_layers=%d", m.NumExperts, m.TopKExperts, m.MoELayers),
		})
	}
	if m.SWALayers > 0 || m.SWAWindow > 0 {
		fields = append(fields, CardField{
			Label: "Sliding window",
			Value: fmt.Sprintf("full=%d swa=%d window=%d", m.FullLayers, m.SWALayers, m.SWAWindow),
		})
	}
	if m.SSMLayers > 0 || m.SSMStateBytes > 0 {
		fields = append(fields, CardField{
			Label: "SSM",
			Value: fmt.Sprintf("layers=%d state_bytes=%.0f", m.SSMLayers, m.SSMStateBytes),
		})
	}
	if len(m.Capabilities) > 0 {
		fields = append(fields, CardField{Label: "Capabilities", Value: strings.Join(m.Capabilities, ", ")})
	}
	shaLabel := "unverified (provide via --catalog-models overlay)"
	if strings.TrimSpace(m.WeightsSHA256) != "" {
		shaLabel = m.WeightsSHA256
	}
	sbomLabel := "unverified"
	if m.HasModelSBOM {
		sbomLabel = "verified"
	}
	fields = append(fields,
		CardField{Label: "License", Value: orDash(m.LicenseSPDX)},
		CardField{Label: "Origin", Value: orDash(m.OriginRegion)},
		CardField{Label: "Weights SHA-256", Value: shaLabel},
		CardField{Label: "Model SBOM", Value: sbomLabel},
	)
	if m.Artifacts.MLXRepo4bit != "" {
		fields = append(fields, CardField{Label: "MLX 4-bit repo", Value: m.Artifacts.MLXRepo4bit})
	}
	if m.Artifacts.GGUFRepo != "" {
		fields = append(fields, CardField{Label: "GGUF repo", Value: m.Artifacts.GGUFRepo})
	}
	if m.Artifacts.OllamaTag != "" {
		fields = append(fields, CardField{Label: "Ollama tag", Value: m.Artifacts.OllamaTag})
	}
	return fields
}

// FormatCard renders a ModelSpec as a plain-text detail card for CLI output.
func (m ModelSpec) FormatCard() string {
	fields := m.CardFields()
	var b strings.Builder
	b.WriteString("Model card (inform ModelSpec)\n")
	width := 0
	for _, f := range fields {
		if len(f.Label) > width {
			width = len(f.Label)
		}
	}
	for _, f := range fields {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, f.Label, f.Value)
	}
	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func almostNeq(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d > 0.05
}

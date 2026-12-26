package rawtherapee

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

func PlanSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["intent"],"properties":{"intent":{"type":"string","maxLength":500},"exposure":{"type":"number","minimum":-3,"maximum":3},"contrast":{"type":"integer","minimum":-40,"maximum":40},"saturation":{"type":"integer","minimum":-40,"maximum":40},"highlights":{"type":"integer","minimum":0,"maximum":100,"description":"Compress highlights."},"shadows":{"type":"integer","minimum":0,"maximum":100,"description":"Lift shadows."},"temperature":{"type":"integer","minimum":2000,"maximum":12000,"description":"Kelvin. Omit to keep the original white balance."},"crop":{"type":"object","additionalProperties":false,"required":["x","y","width","height"],"properties":{"x":{"type":"integer","minimum":0},"y":{"type":"integer","minimum":0},"width":{"type":"integer","minimum":16},"height":{"type":"integer","minimum":16}}}}}`)
}

func DecodePlan(payload []byte, protection Protection) (Plan, error) {
	var plan Plan
	if len(payload) > 8192 || !json.Valid(payload) || !bytes.HasPrefix(bytes.TrimSpace(payload), []byte("{")) {
		return plan, errors.New("invalid render plan")
	}
	fields, err := decodeFields(payload, map[string]bool{"intent": true, "exposure": true, "contrast": true, "saturation": true, "highlights": true, "shadows": true, "temperature": true, "crop": true})
	if err != nil {
		return plan, err
	}
	if crop, ok := fields["crop"]; ok {
		keys, err := decodeFields(crop, map[string]bool{"x": true, "y": true, "width": true, "height": true})
		if err != nil || len(keys) != 4 {
			return plan, errors.New("crop must give x, y, width, and height")
		}
	}
	if err := json.Unmarshal(payload, &plan); err != nil {
		return Plan{}, fmt.Errorf("invalid adjustment parameters: %w", err)
	}
	if _, hasTemperature := fields["temperature"]; hasTemperature && plan.Temperature == 0 {
		return Plan{}, errors.New("temperature is outside the allowed range")
	}
	return plan, plan.Validate(protection)
}

func decodeFields(payload []byte, allowed map[string]bool) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errors.New("adjustments must be an object")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, ok := key.(string)
		if !ok || !allowed[name] {
			return nil, errors.New("unknown adjustment")
		}
		if _, duplicate := fields[name]; duplicate {
			return nil, errors.New("duplicate adjustment")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if bytes.Equal(value, []byte("null")) {
			return nil, errors.New("adjustments cannot be null")
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after adjustments")
	}
	return fields, nil
}

func (plan Plan) Validate(protection Protection) error {
	if strings.TrimSpace(plan.Intent) == "" || len([]rune(plan.Intent)) > 500 {
		return errors.New("provide an adjustment intent of up to 500 characters")
	}
	if protection.Width < 16 || protection.Height < 16 || protection.Width > 20000 || protection.Height > 20000 || int64(protection.Width)*int64(protection.Height) > 120_000_000 {
		return errors.New("missing or unsupported oriented source dimensions")
	}
	if math.IsNaN(plan.Exposure) || math.IsInf(plan.Exposure, 0) || plan.Exposure < -3 || plan.Exposure > 3 ||
		plan.Contrast < -40 || plan.Contrast > 40 || plan.Saturation < -40 || plan.Saturation > 40 ||
		plan.Highlights < 0 || plan.Highlights > 100 || plan.Shadows < 0 || plan.Shadows > 100 ||
		(plan.Temperature != 0 && (plan.Temperature < 2000 || plan.Temperature > 12000)) {
		return errors.New("adjustment outside allowed range")
	}
	if crop := plan.Crop; crop != nil {
		if protection.LockFrame {
			return errors.New("cropping is blocked by frame protection")
		}
		if crop.X < 0 || crop.Y < 0 || crop.Width < 16 || crop.Height < 16 ||
			crop.Width > protection.Width || crop.Height > protection.Height ||
			crop.X > protection.Width-crop.Width || crop.Y > protection.Height-crop.Height {
			return errors.New("crop is outside the oriented source dimensions")
		}
	}
	return nil
}

func profile(plan Plan) []byte {
	var pp3 strings.Builder
	fmt.Fprintf(&pp3, "[Version]\nAppVersion=5.13\nVersion=350\n\n[Exposure]\nAuto=false\nCompensation=%f\nContrast=%d\nSaturation=%d\n", plan.Exposure, plan.Contrast, plan.Saturation)
	if plan.Highlights != 0 || plan.Shadows != 0 {
		fmt.Fprintf(&pp3, "\n[Shadows & Highlights]\nEnabled=true\nHighlights=%d\nShadows=%d\n", plan.Highlights, plan.Shadows)
	}
	if plan.Temperature != 0 {
		fmt.Fprintf(&pp3, "\n[White Balance]\nEnabled=true\nSetting=Custom\nTemperature=%d\nGreen=1\n", plan.Temperature)
	}
	pp3.WriteString("\n[Crop]\nFixedRatio=false\n")
	if crop := plan.Crop; crop != nil {
		fmt.Fprintf(&pp3, "Enabled=true\nX=%d\nY=%d\nW=%d\nH=%d\n", crop.X, crop.Y, crop.Width, crop.Height)
	} else {
		pp3.WriteString("Enabled=false\n")
	}
	pp3.WriteString("\n[Resize]\nEnabled=false\n\n[Framing]\nEnabled=false\n\n[Color Management]\nOutputProfile=RTv4_sRGB\n\n[MetaData]\nMode=2\n")
	return []byte(pp3.String())
}

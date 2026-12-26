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
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["intent"],"dependentRequired":{"tint":["temperature"]},"properties":{
"intent":{"type":"string","minLength":1,"maxLength":500},
"exposure":{"type":"number","minimum":-3,"maximum":3},
"contrast":{"type":"integer","minimum":-40,"maximum":40},
"saturation":{"type":"integer","minimum":-40,"maximum":40},
"highlights":{"type":"integer","minimum":0,"maximum":100,"description":"Compress highlights."},
"shadows":{"type":"integer","minimum":0,"maximum":100,"description":"Lift shadows."},
"temperature":{"type":"integer","minimum":2000,"maximum":12000,"description":"Kelvin. Omit to keep the original white balance."},
"tint":{"type":"integer","minimum":-25,"maximum":25,"description":"White-balance tint on the magenta-green axis. Negative is magenta, positive is green. Requires temperature."},
"crop":{"type":"object","additionalProperties":false,"required":["x","y","width","height"],"properties":{"x":{"type":"integer","minimum":0},"y":{"type":"integer","minimum":0},"width":{"type":"integer","minimum":16},"height":{"type":"integer","minimum":16}}},
"tone":{"type":"integer","minimum":-30,"maximum":30,"description":"Midtone brightness."},
"vibrance":{"type":"integer","minimum":-40,"maximum":40,"description":"Adjust lower saturation colors with skin protection."},
"black_point":{"type":"integer","minimum":0,"maximum":12,"description":"Input luminance in percent mapped to black."},
"white_point":{"type":"integer","minimum":88,"maximum":100,"description":"Input luminance in percent mapped to white."},
"curve":{"type":"array","minItems":1,"maxItems":6,"description":"Interior luminance points. Both x and y must increase, x spacing must be at least 0.025, and abs(x-y) must not exceed 0.2.","items":{"type":"object","additionalProperties":false,"required":["x","y"],"properties":{"x":{"type":"number","minimum":0.05,"maximum":0.95},"y":{"type":"number","minimum":0.02,"maximum":0.98}}}},
"split_toning":{"type":"object","additionalProperties":false,"required":["shadow_hue","shadow_saturation","highlight_hue","highlight_saturation"],"properties":{"shadow_hue":{"type":"integer","minimum":0,"maximum":359},"shadow_saturation":{"type":"integer","minimum":0,"maximum":30},"highlight_hue":{"type":"integer","minimum":0,"maximum":359},"highlight_saturation":{"type":"integer","minimum":0,"maximum":30}}},
"denoise":{"type":"integer","minimum":0,"maximum":60},
"sharpen":{"type":"integer","minimum":0,"maximum":100},
"straighten":{"type":"number","minimum":-5,"maximum":5,"description":"Rotation in degrees. Requires an unlocked frame and cannot be combined with crop."},
"lens_correction":{"type":"boolean","description":"Allow automatic Lensfun correction when a profile matches. Requires an unlocked frame and cannot be combined with crop."}
}}`)
}

func DecodePlan(payload []byte, protection Protection) (Plan, error) {
	var plan Plan
	if len(payload) > 8192 || !json.Valid(payload) || !bytes.HasPrefix(bytes.TrimSpace(payload), []byte("{")) {
		return plan, errors.New("invalid render plan")
	}
	fields, err := decodeFields(payload, map[string]bool{
		"intent": true, "exposure": true, "contrast": true, "saturation": true, "highlights": true, "shadows": true,
		"temperature": true, "tint": true, "crop": true, "tone": true, "vibrance": true, "black_point": true, "white_point": true,
		"curve": true, "split_toning": true, "denoise": true, "sharpen": true, "straighten": true, "lens_correction": true,
	})
	if err != nil {
		return plan, err
	}
	if crop, ok := fields["crop"]; ok {
		keys, err := decodeFields(crop, map[string]bool{"x": true, "y": true, "width": true, "height": true})
		if err != nil || len(keys) != 4 {
			return plan, errors.New("crop must give x, y, width, and height")
		}
	}
	if toning, ok := fields["split_toning"]; ok {
		keys, err := decodeFields(toning, map[string]bool{"shadow_hue": true, "shadow_saturation": true, "highlight_hue": true, "highlight_saturation": true})
		if err != nil || len(keys) != 4 {
			return plan, errors.New("split toning must give both shadow and highlight hues and saturations")
		}
	}
	if curve, ok := fields["curve"]; ok {
		var points []json.RawMessage
		if err := json.Unmarshal(curve, &points); err != nil || len(points) < 1 || len(points) > 6 {
			return plan, errors.New("curve must have one to six interior points")
		}
		for _, point := range points {
			keys, err := decodeFields(point, map[string]bool{"x": true, "y": true})
			if err != nil || len(keys) != 2 {
				return plan, errors.New("each curve point must give x and y")
			}
		}
	}
	if err := json.Unmarshal(payload, &plan); err != nil {
		return Plan{}, fmt.Errorf("invalid adjustment parameters: %w", err)
	}
	if _, hasTemperature := fields["temperature"]; hasTemperature && plan.Temperature == 0 {
		return Plan{}, errors.New("temperature is outside the allowed range")
	}
	if _, hasTint := fields["tint"]; hasTint && plan.Temperature == 0 {
		return Plan{}, errors.New("white-balance tint requires a temperature")
	}
	if _, hasWhitePoint := fields["white_point"]; hasWhitePoint && plan.WhitePoint == 0 {
		return Plan{}, errors.New("white point is outside the allowed range")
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
	if err := plan.validateV2(protection); err != nil {
		return err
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

func (plan Plan) validateV2(protection Protection) error {
	if plan.Tint < -25 || plan.Tint > 25 || (plan.Tint != 0 && plan.Temperature == 0) {
		return errors.New("white-balance tint must be within -25 to 25 and requires a temperature")
	}
	if plan.Tone < -30 || plan.Tone > 30 || plan.Vibrance < -40 || plan.Vibrance > 40 ||
		plan.BlackPoint < 0 || plan.BlackPoint > 12 || (plan.WhitePoint != 0 && (plan.WhitePoint < 88 || plan.WhitePoint > 100)) ||
		plan.Denoise < 0 || plan.Denoise > 60 || plan.Sharpen < 0 || plan.Sharpen > 100 ||
		!within(plan.Straighten, -5, 5) {
		return errors.New("second-generation adjustment outside allowed range")
	}
	if split := plan.SplitToning; split != nil && (split.ShadowHue < 0 || split.ShadowHue > 359 ||
		split.HighlightHue < 0 || split.HighlightHue > 359 || split.ShadowSaturation < 0 ||
		split.ShadowSaturation > 30 || split.HighlightSaturation < 0 || split.HighlightSaturation > 30) {
		return errors.New("split toning outside allowed range")
	}
	if len(plan.Curve) > 6 {
		return errors.New("curve must have at most six interior points")
	}
	previous := CurvePoint{}
	for _, point := range plan.Curve {
		const tolerance = 1e-9
		if !within(point.X, 0.05, 0.95) || !within(point.Y, 0.02, 0.98) || math.Abs(point.X-point.Y) > 0.2+tolerance ||
			point.X-previous.X < 0.025-tolerance || point.Y <= previous.Y {
			return errors.New("curve points are outside range or do not increase")
		}
		previous = point
	}
	if plan.Straighten != 0 || plan.LensCorrection {
		if protection.LockFrame {
			return errors.New("straightening and lens correction are blocked by frame protection")
		}
		if plan.Crop != nil {
			return errors.New("straightening and lens correction cannot be combined with source-coordinate cropping")
		}
	}
	return nil
}

func within(value, low, high float64) bool {
	return value >= low && value <= high
}

func (plan Plan) hasV2Adjustments() bool {
	return plan.Tint != 0 || plan.Tone != 0 || plan.Vibrance != 0 || plan.BlackPoint != 0 || plan.WhitePoint != 0 || len(plan.Curve) != 0 ||
		plan.SplitToning != nil || plan.Denoise != 0 || plan.Sharpen != 0 || plan.Straighten != 0 || plan.LensCorrection
}

func profile(plan Plan) []byte {
	var pp3 strings.Builder
	fmt.Fprintf(&pp3, "[Version]\nAppVersion=5.13\nVersion=350\n\n[Exposure]\nAuto=false\nCompensation=%f\nContrast=%d\nSaturation=%d\n", plan.Exposure, plan.Contrast, plan.Saturation)
	writeTone(&pp3, plan)
	if plan.Highlights != 0 || plan.Shadows != 0 {
		fmt.Fprintf(&pp3, "\n[Shadows & Highlights]\nEnabled=true\nHighlights=%d\nShadows=%d\n", plan.Highlights, plan.Shadows)
	}
	if plan.Temperature != 0 {
		fmt.Fprintf(&pp3, "\n[White Balance]\nEnabled=true\nSetting=Custom\nTemperature=%d\nGreen=%g\n", plan.Temperature, float64(100+plan.Tint)/100)
	}
	writeV2Tools(&pp3, plan)
	pp3.WriteString("\n[Crop]\nFixedRatio=false\n")
	if crop := plan.Crop; crop != nil {
		fmt.Fprintf(&pp3, "Enabled=true\nX=%d\nY=%d\nW=%d\nH=%d\n", crop.X, crop.Y, crop.Width, crop.Height)
	} else {
		pp3.WriteString("Enabled=false\n")
	}
	pp3.WriteString("\n[Resize]\nEnabled=false\n\n[Framing]\nEnabled=false\n\n[Color Management]\nOutputProfile=RTv4_sRGB\n\n[MetaData]\nMode=2\n")
	return []byte(pp3.String())
}

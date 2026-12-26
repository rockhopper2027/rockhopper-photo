package rawtherapee

import (
	"fmt"
	"strings"
)

func writeTone(pp3 *strings.Builder, plan Plan) {
	if plan.Tone != 0 {
		fmt.Fprintf(pp3, "Brightness=%d\n", plan.Tone)
	}
	if len(plan.Curve) == 0 && plan.BlackPoint == 0 && (plan.WhitePoint == 0 || plan.WhitePoint == 100) {
		return
	}
	black, white := float64(plan.BlackPoint)/100, float64(plan.WhitePoint)/100
	if white == 0 {
		white = 1
	}
	// NURBS uses a monotone polygon for these control points. The curve is
	// constant beyond either endpoint, which sets the black and white points.
	fmt.Fprintf(pp3, "CurveMode=Luminance\nCurve=3;%.8f;0;", black)
	for _, point := range plan.Curve {
		fmt.Fprintf(pp3, "%.8f;%.8f;", black+point.X*(white-black), point.Y)
	}
	fmt.Fprintf(pp3, "%.8f;1;\n", white)
}

func writeV2Tools(pp3 *strings.Builder, plan Plan) {
	if plan.Vibrance != 0 {
		fmt.Fprintf(pp3, "\n[Vibrance]\nEnabled=true\nPastels=%d\nSaturated=0\nPastSatTog=false\nProtectSkins=true\nAvoidColorShift=true\n", plan.Vibrance)
	}
	if split := plan.SplitToning; split != nil && (split.ShadowSaturation != 0 || split.HighlightSaturation != 0) {
		fmt.Fprintf(pp3, "\n[ColorToning]\nEnabled=true\nMethod=Splitlr\nLumamode=true\nShadowsColorSaturation=%d;%d;\nHighlightsColorSaturation=%d;%d;\n",
			split.ShadowSaturation, split.ShadowHue, split.HighlightSaturation, split.HighlightHue)
	}
	if plan.Denoise != 0 {
		fmt.Fprintf(pp3, "\n[Directional Pyramid Denoising]\nEnabled=true\nLMethod=SLI\nCMethod=MAN\nC2Method=MANU\nLuma=%d\nLdetail=50\nChroma=%d\nAutoGain=false\n", plan.Denoise, plan.Denoise/2)
	}
	if plan.Sharpen != 0 {
		fmt.Fprintf(pp3, "\n[Sharpening]\nEnabled=true\nMethod=usm\nRadius=0.65\nAmount=%d\nHalocontrolEnabled=true\nHalocontrolAmount=85\n", plan.Sharpen*2)
	}
	if plan.Straighten != 0 || plan.LensCorrection {
		pp3.WriteString("\n[Common Properties for Transformations]\nAutoFill=true\n")
	}
	if plan.Straighten != 0 {
		fmt.Fprintf(pp3, "\n[Rotation]\nDegree=%.8f\n", plan.Straighten)
	}
	if plan.LensCorrection {
		pp3.WriteString("\n[LensProfile]\nLcMode=lfauto\nUseDistortion=true\nUseVignette=true\nUseCA=false\n")
	}
}

// RawTherapee applies the three ordinary EXIF rotations itself for JPEG.
// The mirrored EXIF values need an explicit coarse rotation and/or flip.
func jpegOrientationProfile(orientation int) string {
	const section = "\n[Coarse Transformation]\n"
	switch orientation {
	case 2:
		return section + "HorizontalFlip=true\n"
	case 4:
		return section + "VerticalFlip=true\n"
	case 5:
		return section + "Rotate=90\nHorizontalFlip=true\n"
	case 7:
		return section + "Rotate=90\nVerticalFlip=true\n"
	default:
		return ""
	}
}

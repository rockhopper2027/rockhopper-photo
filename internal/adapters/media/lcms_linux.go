//go:build linux && (amd64 || arm64)

package media

import "github.com/ebitengine/purego"

func loadCMS() *cmsAPI {
	handle, err := purego.Dlopen("liblcms2.so.2", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	api := &cmsAPI{}
	symbols := []struct {
		name     string
		function any
	}{
		{"cmsOpenProfileFromMem", &api.openProfile},
		{"cmsCloseProfile", &api.closeProfile},
		{"cmsCreate_sRGBProfile", &api.createSRGB},
		{"cmsGetColorSpace", &api.space},
		{"cmsCreateTransform", &api.createTransform},
		{"cmsDeleteTransform", &api.deleteTransform},
		{"cmsDoTransform", &api.transform},
		{"cmsGetEncodedCMMversion", &api.version},
	}
	for _, symbol := range symbols {
		address, err := purego.Dlsym(handle, symbol.name)
		if err != nil || address == 0 {
			_ = purego.Dlclose(handle)
			return nil
		}
		purego.RegisterFunc(symbol.function, address)
	}
	// The process-wide API keeps these functions available to all previews.
	return api
}

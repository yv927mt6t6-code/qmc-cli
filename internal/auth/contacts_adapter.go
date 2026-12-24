package auth

import "qmc-attendance/internal/api"

type sealedPosterAdapter struct {
	client *api.SealClient
}

func (a sealedPosterAdapter) PostSeal(path string, plain string) ([]byte, error) {
	return a.client.PostContactSeal(path, plain)
}

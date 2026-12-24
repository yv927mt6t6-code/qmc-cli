package api

// PostContactSeal sends a contact-package payload through the same seal
// request path used by the existing encrypted client.
func (c *SealClient) PostContactSeal(path, plain string) ([]byte, error) {
	return c.post(path, plain)
}

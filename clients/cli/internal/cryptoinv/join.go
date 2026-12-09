package cryptoinv

// joinCertificates fills an endpoint's key, issuer and expiry from the
// Certificate that writes the Secret it names. The Secret itself is never
// read: the match is on Certificate.spec.secretName, in the endpoint's own
// namespace and then in the mesh root namespace (where an Istio gateway's
// credentialName usually lives).
func joinCertificates(items []Item, meshRoot string) {
	bySecret := map[string]int{}
	for i, it := range items {
		if it.Role == RoleCertificate && it.secretName != "" {
			bySecret[it.secretNS+"/"+it.secretName] = i
		}
	}
	for i := range items {
		it := &items[i]
		if it.Role != RoleTLSEndpoint || it.secretName == "" {
			continue
		}
		idx, ok := bySecret[it.secretNS+"/"+it.secretName]
		if !ok {
			idx, ok = bySecret[meshRoot+"/"+it.secretName]
		}
		if !ok {
			continue
		}
		cert := items[idx]
		it.KeyAlgorithm, it.KeySize = cert.KeyAlgorithm, cert.KeySize
		it.Issuer, it.NotAfter = cert.Issuer, cert.NotAfter
		it.certRef = cert.Namespace + "/" + cert.Name
	}
}

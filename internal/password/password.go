// Package password hashes and verifies user passwords with bcrypt.
package password

import "golang.org/x/crypto/bcrypt"

// cost is bcrypt's work factor for every stored password.
var cost = 12

// UseMinCostForTests drops the work factor to bcrypt's minimum, for test
// binaries only: call it from TestMain before any test runs. A cost-12 hash
// takes about a second under -race, and auth-svc's handler tests hash a
// password in almost every test. Verify reads the cost from the hash, so
// hashes of either cost check the same way.
func UseMinCostForTests() { cost = bcrypt.MinCost }

func Hash(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), cost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func Verify(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

package identity

import "testing"

// B4-10: the cost of the password hash at the work a server uses, to be read before G34 opens the console to the
// internet. Each sign-in try, recheck and setup costs one; internal/auth runs none before the request is admitted (the
// address is not banned and the account is not slowed down). Run with:
//
//	go test ./internal/identity -run '^$' -bench PasswordHash
func BenchmarkPasswordHash(b *testing.B) {
	saved := hashIterations
	hashIterations = defaultHashIterations
	defer func() { hashIterations = saved }()
	b.Run("hash", func(b *testing.B) {
		for range b.N {
			if _, err := HashPassword("violet staple 4 river"); err != nil {
				b.Fatal(err)
			}
		}
	})
	p, err := HashPassword("violet staple 4 river")
	if err != nil {
		b.Fatal(err)
	}
	b.Run("matches", func(b *testing.B) {
		for range b.N {
			if !p.Matches("violet staple 4 river") {
				b.Fatal("no match")
			}
		}
	})
	b.Run("no-person", func(b *testing.B) {
		for range b.N {
			NoMatch("violet staple 4 river")
		}
	})
}

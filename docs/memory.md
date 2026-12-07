# Runtime and secret handling

The runtime has a 512 MiB linear-memory ceiling and a 16 MiB JSON limit. No filesystem or network
is exposed to production WebAssembly. WASI randomness comes from `crypto/rand.Reader`. Key
handles are never reused, keys are wiped in place, request and response buffers are wiped after
each call, and the host wipes the stack. Closing wipes linear memory. `IDAccountFromPhraseBytes`,
`IDAccountFromSeed`, `IDAccountFromKeystore` and the keystore functions take phrases, seeds and
passwords as byte slices, send them without making Go strings of them and wipe the slices on return.
`IDAccountFromKeystore` opens the keystore inside the module, so that the phrase it holds never
reaches Go. Go strings cannot be wiped, and neither Go nor WebAssembly execution gives a
constant-time guarantee. Keep phrases short lived and prefer the byte inputs.

The memory test of the Go package (`TestKeystoreAccountLeavesNoPhraseOrSeed`) looks at what remains
in the module's memory once an account opened from a keystore is released. It cannot see a copy that
was made and freed during the call, because the next allocations of the same call reuse that block
and wipe it. Those copies are checked by the module's own memory test, which inspects each block as
it is freed; the Go package runs it as the seventh subtest of `TestSharedVectorRunners`, which needs
`SDK_VECTOR_MODULES`. Run that test with the variable set, or the copies made while a keystore is
opened are not checked from Go at all.

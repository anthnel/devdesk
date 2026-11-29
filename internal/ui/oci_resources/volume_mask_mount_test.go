package ociresources

import (
	"reflect"
	"strings"
	"testing"
)

// OC-44 (DEVDESK-855), review follow-up: the mount options of a CIFS volume (`Options.o`) are
// read as mount.cifs reads them. The documents are HAND-WRITTEN, NOT RECORDED.
//
//   - `pass`, `passwd`, `password2` and `pwd` are secrets whatever the matcher says;
//   - a doubled comma is a literal comma of the value, so a sensitive value runs to the next
//     SINGLE comma;
//   - `user=` and `username=` may carry `user%password`: the part after `%` is hidden;
//   - a run of three commas cannot be read: the whole list is hidden (over-masking is fine);
//   - an `Options` key that is sensitive is hidden whatever type its value has.
func TestTheMountOptionsOfAVolumeAreReadAsMountCifsReadsThem(t *testing.T) {
	maskable := maskableVolume(t)
	for _, tc := range []struct {
		name    string
		o       string
		want    string
		count   int
		secrets []string
	}{
		{"pass is the kernel alias of password", "username=u,pass=zz9,vers=3.0", "username=u,pass=********,vers=3.0", 1, []string{"zz9"}},
		{"passwd, password2 and pwd", "passwd=a1,password2=b2,PWD=c3,rw", "passwd=********,password2=********,PWD=********,rw", 3, []string{"a1", "b2", "c3"}},
		{"a doubled comma is part of the password", "password=Zq,,Wx,x=1", "password=********,x=1", 1, []string{"Zq", "Wx"}},
		{"a doubled comma at the end", "rw,password=Zq,,", "rw,password=********", 1, []string{"Zq"}},
		{"a doubled comma in an option that is not sensitive stays as it was", "rw,ctx=a,,b,password=p1", "rw,ctx=a,,b,password=********", 1, []string{"p1"}},
		{"the password after a percent sign", "username=u%motdepasse,vers=3.0", "username=u%********,vers=3.0", 1, []string{"motdepasse"}},
		{"user= too, and an empty password", "user=u%,vers=3.0", "user=u%********,vers=3.0", 1, nil},
		{"a user name with no percent sign is shown", "username=u,vers=3.0", "username=u,vers=3.0", 0, nil},
		{"three commas cannot be read: the list is hidden whole", "password=a,,,b,rw", volMask, 1, []string{"a", "b", "rw"}},
		{"a path after credentials may be over-masked", "credentials=/etc/smb.creds,rw", "credentials=********,rw", 1, []string{"smb.creds"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := `[{"Name":"v","Driver":"local","Options":{"o":` + volJSONString(t, tc.o) + `,"type":"cifs"}}]`
			want := `[{"Name":"v","Driver":"local","Options":{"o":` + volJSONString(t, tc.want) + `,"type":"cifs"}}]`

			got, count, err := maskable.Mask([]byte(doc), nil)

			if err != nil {
				t.Fatalf("Mask() error = %v", err)
			}
			if count != tc.count {
				t.Errorf("Mask() hid %d values, want %d", count, tc.count)
			}
			if !reflect.DeepEqual(volDecodeJSON(t, string(got)), volDecodeJSON(t, want)) {
				t.Errorf("Mask() =\n%s\nwant\n%s", got, want)
			}
			for _, secret := range tc.secrets {
				if len(secret) > 1 && strings.Contains(string(got), secret) {
					t.Errorf("the masked document still holds %q:\n%s", secret, got)
				}
			}
		})
	}
}

// A sensitive key whose value is not a string is hidden whole, and what follows is untouched.
func TestASensitiveOptionKeyWithAValueThatIsNotAStringIsHidden(t *testing.T) {
	maskable := maskableVolume(t)
	for name, value := range map[string]string{
		"a number": `12345`, "an array": `["a", "b"]`, "an object": `{"x": {"y": 1}}`, "null": `null`, "a boolean": `true`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := "[{\"Name\":\"v\",\"Options\":{\"password\": " + value + ",\n  \"type\":\"cifs\"}}]"
			want := "[{\"Name\":\"v\",\"Options\":{\"password\": \"" + volMask + "\",\n  \"type\":\"cifs\"}}]"

			got, count, err := maskable.Mask([]byte(doc), nil)

			if err != nil {
				t.Fatalf("Mask() error = %v", err)
			}
			if count != 1 || string(got) != want {
				t.Errorf("Mask() = %q (count %d), want %q (count 1)", got, count, want)
			}
		})
	}
}

func volJSONString(t *testing.T, s string) string {
	t.Helper()
	literal, err := volEncodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return literal
}

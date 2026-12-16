package activity

import "testing"

func TestParseAppInfo(t *testing.T) {
	tests := []struct {
		name string
		info string
		want string
	}{
		{
			name: "bundle path wins over short name",
			info: "\"Code\" ASN:0x0-0x17017: (in front) \n" +
				"    bundleID=\"com.microsoft.VSCode\"\n" +
				"    bundle path=\"/Applications/Visual Studio Code.app\"\n" +
				"    executable path=\"/Applications/Visual Studio Code.app/Contents/MacOS/Code\"\n",
			want: "Visual Studio Code",
		},
		{
			name: "falls back to the quoted name",
			info: "\"Code\" ASN:0x0-0x17017: (in front) \n" +
				"    bundle path=[ NULL ] \n",
			want: "Code",
		},
		{
			name: "system app",
			info: "\"Terminal\" ASN:0x0-0x1234: (in front) \n" +
				"    bundle path=\"/System/Applications/Utilities/Terminal.app\"\n",
			want: "Terminal",
		},
		{
			name: "unparseable",
			info: "no quotes here",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseAppInfo(tt.info); got != tt.want {
				t.Fatalf("parseAppInfo() = %q, want %q", got, tt.want)
			}
		})
	}
}

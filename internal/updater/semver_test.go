package updater

import "testing"

func TestCompareSemVer(t *testing.T) {
	tests := []struct {
		v1       string
		v2       string
		expected int // -1 (v1 < v2), 0 (v1 == v2), 1 (v1 > v2)
		desc     string
	}{
		{"v0.6.3", "v0.6.4", -1, "패치 버전 증가"},
		{"v0.6.4", "v0.6.3", 1, "패치 버전 감소"},
		{"v0.6.3", "v0.7.0", -1, "마이너 버전 증가"},
		{"v1.0.0", "v0.9.9", 1, "메이저 버전 증가"},
		{"v0.6.3", "v0.6.3", 0, "동일 정식 버전"},
		{"0.6.3", "v0.6.3", 0, "접두사 v 유무 동일"},
		{"v0.6.3-alpha1", "v0.6.3", -1, "사전 릴리즈 < 정식 버전"},
		{"v0.6.3", "v0.6.3-beta1", 1, "정식 버전 > 사전 릴리즈"},
		{"v0.6.3-rc2", "v0.6.3", -1, "RC 버전 < 정식 버전"},
		{"v0.6.3-alpha1", "v0.6.3-beta1", -1, "alpha < beta (사용자 케이스)"},
		{"v0.6.3-beta1", "v0.6.3-alpha1", 1, "beta > alpha"},
		{"v0.6.3-beta2", "v0.6.3-rc1", -1, "beta < rc"},
		{"v0.6.3-beta1", "v0.6.3-beta2", -1, "beta1 < beta2"},
		{"v0.6.3-beta2", "v0.6.3-beta10", -1, "beta2 < beta10 (숫자 정렬)"},
		{"v0.6.3-beta10", "v0.6.3-beta2", 1, "beta10 > beta2"},
		{"v0.6.3-alpha1", "v0.6.3-alpha1", 0, "동일 사전 릴리즈"},
		{"v0.6.2-Beta2", "v0.6.3-alpha1", -1, "이전 패치의 Beta < 다음 패치의 Alpha"},
	}

	for _, tc := range tests {
		actual := CompareSemVer(tc.v1, tc.v2)
		if actual != tc.expected {
			t.Errorf("[%s] CompareSemVer(%q, %q) = %d; want %d", tc.desc, tc.v1, tc.v2, actual, tc.expected)
		}
	}
}

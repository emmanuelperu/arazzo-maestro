package expr

import (
	"strings"
	"testing"
)

func TestParseCondition(t *testing.T) {
	tests := []struct {
		in   string
		want Condition
		ok   bool
	}{
		{"$statusCode == 200", Condition{Subject: SubjectStatus, Op: "==", Kind: LiteralNumber, Value: "200"}, true},
		{"  $statusCode>=500 ", Condition{Subject: SubjectStatus, Op: ">=", Kind: LiteralNumber, Value: "500"}, true},
		{"$response.body#/totalPrice > 0", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "totalPrice", Op: ">", Kind: LiteralNumber, Value: "0"}, true},
		{"$response.body#/price <= -1.5e2", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "price", Op: "<=", Kind: LiteralNumber, Value: "-1.5e2"}, true},
		{"$response.body#/status == 'OK'", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "status", Op: "==", Kind: LiteralString, Value: "OK"}, true},
		{`$response.body#/status != "REFUSED"`, Condition{Subject: SubjectBody, HasPointer: true, Pointer: "status", Op: "!=", Kind: LiteralString, Value: "REFUSED"}, true},
		{"$response.body#/note == 'it''s done'", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "note", Op: "==", Kind: LiteralString, Value: "it's done"}, true},
		{"$response.body#/a == ''", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "a", Op: "==", Kind: LiteralString, Value: ""}, true},
		{"$response.body#/paid == true", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "paid", Op: "==", Kind: LiteralBool, Value: "true"}, true},
		{"$response.body != null", Condition{Subject: SubjectBody, Op: "!=", Kind: LiteralNull, Value: "null"}, true},
		{"$response.header.Content-Type == 'application/json'", Condition{Subject: SubjectHeader, HeaderName: "Content-Type", Op: "==", Kind: LiteralString, Value: "application/json"}, true},

		{"$response.body#/ == 'x'", Condition{Subject: SubjectBody, HasPointer: true, Op: "==", Kind: LiteralString, Value: "x"}, true},
		{"$response.body#/a<b == 1", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "a<b", Op: "==", Kind: LiteralNumber, Value: "1"}, true},
		{"$response.body#/a!=b!=2", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "a!=b", Op: "!=", Kind: LiteralNumber, Value: "2"}, true},
		{"$response.body#/x == 'a==b'", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "x", Op: "==", Kind: LiteralString, Value: "a==b"}, true},
		{"$response.header.X-Odd! == 'y'", Condition{Subject: SubjectHeader, HeaderName: "X-Odd!", Op: "==", Kind: LiteralString, Value: "y"}, true},
		{"$response.body#/n >= 'b'", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "n", Op: ">=", Kind: LiteralString, Value: "b"}, true},

		{"$response.body#/paid > true", Condition{}, false},
		{"$response.body <= null", Condition{}, false},
		{"$response.body#/a b == 1", Condition{}, false},
		{"$statusCode == 200 && $response.body != null", Condition{}, false},
		{"$response.body#/a == 'x' || $statusCode == 1", Condition{}, false},
		{"$response.body#/a == 'x' && $response.body#/b == 'y'", Condition{}, false},
		{"!($statusCode == 200)", Condition{}, false},
		{"200 == $statusCode", Condition{}, false},
		{"$statusCode == 'OK'", Condition{}, false},
		{"$response.body#/id == $inputs.id", Condition{}, false},
		{`$response.body#/a == "x"y"`, Condition{}, false},
		{"$response.body#/a == OK", Condition{}, false},
		{"$response.body#/a == 01", Condition{}, false},
		{"$method == 'GET'", Condition{}, false},
		{"$response.header. == 'x'", Condition{}, false},
		{"$statusCode", Condition{}, false},
		{"", Condition{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := ParseCondition(tt.in)
			if ok != tt.ok || got != tt.want {
				t.Errorf("ParseCondition(%q) = %+v, %v; want %+v, %v", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestParseConditionRejectsOversizedInput(t *testing.T) {
	cond := "$response.body#/" + strings.Repeat("<1", maxConditionLen)
	if _, ok := ParseCondition(cond); ok {
		t.Fatal("oversized condition parsed")
	}
}

func TestParseConjunction(t *testing.T) {
	status200 := Condition{Subject: SubjectStatus, Op: "==", Kind: LiteralNumber, Value: "200"}
	tests := []struct {
		in   string
		want []Condition
	}{
		{"$statusCode == 200", []Condition{status200}},
		{"$statusCode == 200 && $response.body != null", []Condition{status200, {Subject: SubjectBody, Op: "!=", Kind: LiteralNull, Value: "null"}}},
		{"$response.body#/a == 'x && y'&&$statusCode == 200", []Condition{{Subject: SubjectBody, HasPointer: true, Pointer: "a", Op: "==", Kind: LiteralString, Value: "x && y"}, status200}},
		{"$response.body#/a == 'it''s && ok' && $statusCode == 200", []Condition{{Subject: SubjectBody, HasPointer: true, Pointer: "a", Op: "==", Kind: LiteralString, Value: "it's && ok"}, status200}},

		{"$statusCode == 200 || $statusCode == 201", nil},
		{"$statusCode == 200 && ($response.body != null)", nil},
		{"$statusCode == 200 && !$response.body", nil},
		{"$statusCode == 200 &&", nil},
		{"$statusCode == 200 && $response.body#/id == $inputs.id", nil},
		{"", nil},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := ParseConjunction(tt.in)
			if ok != (tt.want != nil) || len(got) != len(tt.want) {
				t.Fatalf("ParseConjunction(%q) = %+v, %v; want %+v", tt.in, got, ok, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("operand %d = %+v; want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParseSubject(t *testing.T) {
	tests := []struct {
		in   string
		want Condition
		ok   bool
	}{
		{"$statusCode", Condition{Subject: SubjectStatus}, true},
		{" $response.body ", Condition{Subject: SubjectBody}, true},
		{"$response.body#/a/0", Condition{Subject: SubjectBody, HasPointer: true, Pointer: "a/0"}, true},
		{"$response.header.Content-Type", Condition{Subject: SubjectHeader, HeaderName: "Content-Type"}, true},
		{"$inputs.x", Condition{}, false},
		{"$response.header.", Condition{}, false},
	}
	for _, tt := range tests {
		got, ok := ParseSubject(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("ParseSubject(%q) = %+v, %v; want %+v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

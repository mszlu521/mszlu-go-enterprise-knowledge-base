package main

import (
	"strings"
	"testing"
)

func TestLabeledCorpusIsConsistent(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(corpus.Documents), 4; got != want {
		t.Fatalf("documents = %d, want %d", got, want)
	}
	if got, want := len(corpus.Questions), 4; got != want {
		t.Fatalf("questions = %d, want %d", got, want)
	}
}

func TestCorpusRejectsCrossTenantEvidence(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	corpus.Questions[0].Evidence[0].DocumentID = "doc-vendor-v1"
	err = corpus.Validate()
	if err == nil || !strings.Contains(err.Error(), "another tenant") {
		t.Fatalf("Validate() error = %v, want cross-tenant rejection", err)
	}
}

func TestCorpusRejectsEvidenceQuoteNotInSource(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	corpus.Questions[0].Evidence[0].Quote = "错误率持续下降时按回滚清单恢复"
	err = corpus.Validate()
	if err == nil || !strings.Contains(err.Error(), "not present") {
		t.Fatalf("Validate() error = %v, want quote mismatch", err)
	}
}

func TestCorpusRejectsVisibleButUnauthorizedEvidence(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	corpus.Questions[0].Evidence[0].DocumentID = "doc-security-v1"
	corpus.Questions[0].Evidence[0].Quote = "生产数据库凭证由安全组保管"
	err = corpus.Validate()
	if err == nil || !strings.Contains(err.Error(), "cannot see") {
		t.Fatalf("Validate() error = %v, want audience rejection", err)
	}
}

func TestCorpusRejectsAnswerWithoutEvidence(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	corpus.Questions[0].Evidence = nil
	err = corpus.Validate()
	if err == nil || !strings.Contains(err.Error(), "without evidence") {
		t.Fatalf("Validate() error = %v, want missing evidence rejection", err)
	}
}

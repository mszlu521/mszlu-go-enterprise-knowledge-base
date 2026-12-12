package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type Document struct {
	ID       string   `json:"id"`
	Tenant   string   `json:"tenant"`
	Version  int      `json:"version"`
	Audience []string `json:"audience"`
	Source   string   `json:"source"`
	Text     string   `json:"text"`
}

type Evidence struct {
	DocumentID string `json:"document_id"`
	Quote      string `json:"quote"`
}

type Question struct {
	ID            string     `json:"id"`
	Tenant        string     `json:"tenant"`
	Principal     string     `json:"principal"`
	Question      string     `json:"question"`
	Answer        string     `json:"answer"`
	Evidence      []Evidence `json:"evidence"`
	AbstainReason string     `json:"abstain_reason"`
}

type Corpus struct {
	Documents []Document `json:"documents"`
	Questions []Question `json:"questions"`
}

func LoadCorpus(path string) (Corpus, error) {
	file, err := os.Open(path)
	if err != nil {
		return Corpus{}, fmt.Errorf("open corpus: %w", err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var corpus Corpus
	if err := decoder.Decode(&corpus); err != nil {
		return Corpus{}, fmt.Errorf("decode corpus: %w", err)
	}
	if err := corpus.Validate(); err != nil {
		return Corpus{}, err
	}
	return corpus, nil
}

func (c Corpus) Validate() error {
	documents := make(map[string]Document, len(c.Documents))
	for _, doc := range c.Documents {
		if doc.ID == "" || doc.Tenant == "" || doc.Version < 1 || doc.Source == "" || doc.Text == "" {
			return fmt.Errorf("document has an empty required field: %q", doc.ID)
		}
		if _, exists := documents[doc.ID]; exists {
			return fmt.Errorf("duplicate document id %q", doc.ID)
		}
		documents[doc.ID] = doc
	}
	if len(documents) == 0 {
		return fmt.Errorf("corpus has no documents")
	}

	questionIDs := make(map[string]struct{}, len(c.Questions))
	for _, question := range c.Questions {
		if question.ID == "" || question.Tenant == "" || question.Principal == "" || question.Question == "" {
			return fmt.Errorf("question has an empty required field: %q", question.ID)
		}
		if _, exists := questionIDs[question.ID]; exists {
			return fmt.Errorf("duplicate question id %q", question.ID)
		}
		questionIDs[question.ID] = struct{}{}

		if question.Answer == "" {
			if question.AbstainReason == "" || len(question.Evidence) != 0 {
				return fmt.Errorf("question %q needs either an answer with evidence or an abstain reason", question.ID)
			}
			continue
		}
		if question.AbstainReason != "" || len(question.Evidence) == 0 {
			return fmt.Errorf("question %q has an answer without evidence or also asks to abstain", question.ID)
		}

		for _, ref := range question.Evidence {
			doc, ok := documents[ref.DocumentID]
			if !ok {
				return fmt.Errorf("question %q references missing document %q", question.ID, ref.DocumentID)
			}
			if doc.Tenant != question.Tenant {
				return fmt.Errorf("question %q references another tenant's document %q", question.ID, ref.DocumentID)
			}
			if !contains(doc.Audience, question.Principal) {
				return fmt.Errorf("question %q principal %q cannot see document %q", question.ID, question.Principal, ref.DocumentID)
			}
			if strings.TrimSpace(ref.Quote) == "" || !strings.Contains(doc.Text, ref.Quote) {
				return fmt.Errorf("question %q evidence quote is not present in document %q", question.ID, ref.DocumentID)
			}
		}
	}
	if len(questionIDs) == 0 {
		return fmt.Errorf("corpus has no questions")
	}
	return nil
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

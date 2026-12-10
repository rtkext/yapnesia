package usecases

import (
	"testing"

	"yapnesia/internal/domain/entity"
)

func TestEpisodeFusionRewardsAgreementAndRetainsDistinctEvidence(t *testing.T) {
	first := entity.EpisodeHit{Anchor: entity.EpisodeAnchor{SessionID: "lexical-first", Revision: "r1"}}
	agreed := entity.EpisodeHit{Anchor: entity.EpisodeAnchor{
		SessionID: "agreed", Revision: "r1", Span: entity.EpisodeSpan{Entry: 1, Start: 20, End: 34},
	}}
	structural := agreed
	structural.Anchor.Span.Entry = 2
	hits := fuseEpisodeCandidates(entity.EpisodeCandidateLists{
		Lexical: []entity.EpisodeHit{first, first, agreed}, Structural: []entity.EpisodeHit{structural},
	})
	if len(hits) != 2 || hits[0].Anchor != structural.Anchor ||
		len(hits[0].OtherEvidence) != 1 || hits[0].OtherEvidence[0] != agreed.Anchor {
		t.Fatalf("fusion lost agreement or source spans: %+v", hits)
	}
}

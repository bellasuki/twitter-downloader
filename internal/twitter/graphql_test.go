package twitter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseGraphQLProfileCoreAndLegacy(t *testing.T) {
	// X 2025/2026 mixed core + avatar + privacy + legacy payload.
	raw := []byte(`{
		"data": {
			"user": {
				"result": {
					"__typename": "User",
					"rest_id": "123456789",
					"is_blue_verified": true,
					"core": {
						"name": "Yuumeilyn",
						"screen_name": "yuumeilyn"
					},
					"avatar": {
						"image_url": "https://pbs.twimg.com/profile_images/1/abc_normal.jpg"
					},
					"privacy": {
						"protected": false
					},
					"legacy": {
						"description": "Official profile",
						"followers_count": 1190000,
						"friends_count": 42,
						"media_count": 391,
						"statuses_count": 2100
					}
				}
			}
		}
	}`)

	p, err := ParseGraphQLProfile(raw)
	if err != nil {
		t.Fatalf("ParseGraphQLProfile failed: %v", err)
	}
	if p.ScreenName != "yuumeilyn" || p.Name != "Yuumeilyn" || !p.Verified || p.Followers != 1190000 || p.MediaCount != 391 {
		t.Fatalf("unexpected profile: %+v", p)
	}
	if p.AvatarURL != "https://pbs.twimg.com/profile_images/1/abc_200x200.jpg" {
		t.Fatalf("expected upgraded avatar URL, got %q", p.AvatarURL)
	}
}

func TestParseGraphQLUserMediaGridAndVisibilityWrapper(t *testing.T) {
	raw := []byte(`{
		"data": {
			"user": {
				"result": {
					"timeline_v2": {
						"timeline": {
							"instructions": [
								{
									"type": "TimelineAddEntries",
									"entries": [
										{
											"entryId": "profile-grid-0",
											"content": {
												"items": [
													{
														"entryId": "profile-grid-0-tweet-2001",
														"item": {
															"itemContent": {
																"tweet_results": {
																	"result": {
																		"__typename": "TweetWithVisibilityResults",
																		"tweet": {
																			"__typename": "Tweet",
																			"rest_id": "2001",
																			"views": {"count": "599000"},
																			"core": {
																				"user_results": {
																					"result": {
																						"__typename": "User",
																						"core": {"name": "Yuumeilyn", "screen_name": "yuumeilyn"}
																					}
																				}
																			},
																			"legacy": {
																				"created_at": "Sat Dec 12 10:00:00 +0000 2026",
																				"full_text": "Behind the scenes video clip",
																				"favorite_count": 10200,
																				"retweet_count": 450,
																				"extended_entities": {
																					"media": [
																						{
																							"id_str": "m2001",
																							"type": "video",
																							"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/2001/img.jpg",
																							"original_info": {"width": 1080, "height": 1920},
																							"video_info": {
																								"duration_millis": 7400,
																								"variants": [
																									{"content_type": "application/x-mpegURL", "url": "https://video.twimg.com/ext_tw_video/2001/pl/a.m3u8"},
																									{"bitrate": 2176000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/2001/pu/vid/avc1/720x1280/hd.mp4"},
																									{"bitrate": 10368000, "content_type": "video/mp4", "url": "https://video.twimg.com/amplify_video/2001/vid/avc1/1080x1920/fhd.mp4"}
																								]
																							}
																						}
																					]
																				}
																			}
																		}
																	}
																}
															}
														}
													},
													{
														"entryId": "profile-grid-0-tweet-2002",
														"item": {
															"itemContent": {
																"tweet_results": {
																	"result": {
																		"__typename": "Tweet",
																		"rest_id": "2002",
																		"core": {
																			"user_results": {
																				"result": {
																					"__typename": "User",
																					"legacy": {"name": "Yuumeilyn", "screen_name": "yuumeilyn"}
																				}
																			}
																		},
																		"legacy": {
																			"full_text": "Looping GIF",
																			"favorite_count": 880,
																			"extended_entities": {
																				"media": [
																					{
																						"id_str": "m2002",
																						"type": "animated_gif",
																						"media_url_https": "https://pbs.twimg.com/tweet_video_thumb/2002.jpg",
																						"original_info": {"width": 480, "height": 270},
																						"video_info": {
																							"variants": [
																								{"bitrate": 0, "content_type": "video/mp4", "url": "https://video.twimg.com/tweet_video/2002.mp4"}
																							]
																						}
																					}
																				]
																			}
																		}
																	}
																}
															}
														}
													}
												]
											}
										},
										{
											"entryId": "cursor-bottom-12345",
											"content": {
												"cursorType": "Bottom",
												"value": "DAABCgABNEXTCURSOR"
											}
										}
									]
								}
							]
						}
					}
				}
			}
		}
	}`)

	tweets, cursor, _, err := ParseGraphQLTimeline(raw, false)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if cursor != "DAABCgABNEXTCURSOR" {
		t.Fatalf("cursor = %q, want DAABCgABNEXTCURSOR", cursor)
	}
	if len(tweets) != 2 {
		t.Fatalf("got %d tweets, want 2", len(tweets))
	}
	if tweets[0].ID != "2001" || tweets[0].Views != 599000 || tweets[0].Likes != 10200 || tweets[0].CreatedTimestamp == 0 {
		t.Fatalf("unexpected tweet[0]: %+v", tweets[0])
	}
	if len(tweets[0].Media) != 1 || tweets[0].Media[0].Type != MediaVideo || len(tweets[0].Media[0].Variants) != 2 {
		t.Fatalf("unexpected tweet[0] media: %+v", tweets[0].Media)
	}
	if got := tweets[0].Media[0].ResolutionText(); got != "1080×1920" {
		t.Fatalf("best resolution = %q, want 1080×1920", got)
	}
	if tweets[1].ID != "2002" || len(tweets[1].Media) != 1 || tweets[1].Media[0].Type != MediaGIF {
		t.Fatalf("unexpected tweet[1]: %+v", tweets[1])
	}
}

func TestParseGraphQLViewerScreenName(t *testing.T) {
	if got := ParseGraphQLViewerScreenName([]byte(`{"screen_name":"alice_x"}`)); got != "alice_x" {
		t.Fatalf("settings.json screen_name = %q, want alice_x", got)
	}
	if got := ParseGraphQLViewerScreenName([]byte(`{"data":{"viewer":{"user_results":{"result":{"__typename":"User","core":{"screen_name":"bob_x"}}}}}}`)); got != "bob_x" {
		t.Fatalf("Viewer GraphQL screen_name = %q, want bob_x", got)
	}
}

func TestParseGraphQLProfileStatusUnavailable(t *testing.T) {
	suspended := []byte(`{"data":{"user":{"result":{"__typename":"UserUnavailable","reason":"Suspended"}}}}`)
	prof, reason, err := ParseGraphQLProfileStatus(suspended)
	if err != nil || prof != nil || reason != "Suspended" {
		t.Fatalf("suspended = (%+v, %q, %v), want (nil, Suspended, nil)", prof, reason, err)
	}

	notFound := []byte(`{"data":{"user":{}}}`)
	prof, reason, err = ParseGraphQLProfileStatus(notFound)
	if err != nil || prof != nil || reason != "NotFound" {
		t.Fatalf("notFound = (%+v, %q, %v), want (nil, NotFound, nil)", prof, reason, err)
	}
}

func TestParseGraphQLProfile2026SiblingsAndNonDestructiveMerge(t *testing.T) {
	fullRaw := []byte(`{
		"data": {
			"user": {
				"result": {
					"__typename": "User",
					"rest_id": "998877",
					"core": {"name": "林希威", "screen_name": "linsivvi303"},
					"avatar": {"image_url": "https://pbs.twimg.com/profile_images/9/a_normal.jpg"},
					"banner": {"image_url": "https://pbs.twimg.com/profile_banners/9/1"},
					"profile_bio": {"description": "商业摄影师，希威社创始人"},
					"verification": {"verified": true, "verified_type": "Blue"},
					"relationship_counts": {"followers": 497000, "following": 9},
					"profile_counts": {"media_count": 1904}
				}
			}
		}
	}`)
	full, err := ParseGraphQLProfile(fullRaw)
	if err != nil {
		t.Fatalf("ParseGraphQLProfile failed: %v", err)
	}
	if full.Description != "商业摄影师，希威社创始人" || full.Followers != 497000 || full.MediaCount != 1904 || !full.Verified || full.BannerURL == "" {
		t.Fatalf("unexpected 2026 profile: %+v", full)
	}

	// Merging a slim User stub (missing bio/followers/media_count) must NEVER wipe richer fields.
	slim := &AccountProfile{
		Name:       "林希威",
		ScreenName: "linsivvi303",
		Verified:   true,
	}
	merged := MergeAccountProfile(full, slim)
	if merged.Description != "商业摄影师，希威社创始人" || merged.Followers != 497000 || merged.MediaCount != 1904 {
		t.Fatalf("slim stub overwrote richer profile fields: %+v", merged)
	}
}

func TestParseGraphQLUserVideosFeedAndSkipPromoted(t *testing.T) {
	// Simulates X's 2026 "视频 ⌄" tab feed (direct tweet-* entries + promoted-tweet ad).
	raw := []byte(`{
		"data": {
			"user": {
				"result": {
					"timeline": {
						"timeline": {
							"instructions": [
								{
									"type": "TimelineAddEntries",
									"entries": [
										{
											"entryId": "promoted-tweet-99999",
											"content": {
												"itemContent": {
													"tweet_results": {
														"result": {
															"__typename": "Tweet",
															"rest_id": "99999",
															"legacy": {
																"full_text": "Sponsored ad video",
																"extended_entities": {
																	"media": [{
																		"id_str": "ad1",
																		"type": "video",
																		"media_url_https": "https://pbs.twimg.com/ad.jpg",
																		"video_info": {"variants": [{"bitrate": 1000000, "content_type": "video/mp4", "url": "https://video.twimg.com/ad.mp4"}]}
																	}]
																}
															}
														}
													}
												}
											}
										},
										{
											"entryId": "tweet-3001",
											"content": {
												"itemContent": {
													"tweet_results": {
														"result": {
															"__typename": "Tweet",
															"rest_id": "3001",
															"core": {
																"user_results": {
																	"result": {
																		"__typename": "User",
																		"core": {"name": "林希威", "screen_name": "linsivvi303"}
																	}
																}
															},
															"legacy": {
																"full_text": "新模点点样片花絮SBS",
																"favorite_count": 3200,
																"extended_entities": {
																	"media": [{
																		"id_str": "m3001",
																		"type": "video",
																		"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/3001/img.jpg",
																		"original_info": {"width": 1080, "height": 1920},
																		"video_info": {
																			"duration_millis": 16000,
																			"variants": [
																				{"bitrate": 2176000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/3001/pu/vid/avc1/720x1280/hd.mp4"},
																				{"bitrate": 9500000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/3001/pu/vid/avc1/1080x1920/fhd.mp4"}
																			]
																		}
																	}]
																}
															}
														}
													}
												}
											}
										},
										{
											"entryId": "cursor-bottom-99",
											"content": {"cursorType": "Bottom", "value": "VIDEOS_NEXT_CURSOR"}
										}
									]
								}
							]
						}
					}
				}
			}
		}
	}`)

	tweets, cursor, _, err := ParseGraphQLTimeline(raw, false)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if cursor != "VIDEOS_NEXT_CURSOR" {
		t.Fatalf("cursor = %q, want VIDEOS_NEXT_CURSOR", cursor)
	}
	if len(tweets) != 1 || tweets[0].ID != "3001" {
		t.Fatalf("expected only real video tweet 3001 (skipping promoted ad), got %+v", tweets)
	}
}

func TestParseGraphQLUnifiedCardReusedAmplifyVideo(t *testing.T) {
	// Simulates a reused/externally-linked Amplify video carried inside card.legacy.binding_values.unified_card
	// (such as https://x.com/FTWilms/status/2133821692942463447) with no legacy.extended_entities.media.
	raw := []byte(`{
		"data": {
			"threaded_conversation_with_injections_v2": {
				"instructions": [
					{
						"type": "TimelineAddEntries",
						"entries": [
							{
								"entryId": "tweet-2133821692942463447",
								"content": {
									"itemContent": {
										"tweet_results": {
											"result": {
												"__typename": "Tweet",
												"rest_id": "2133821692942463447",
												"core": {
													"user_results": {
														"result": {
															"__typename": "User",
															"core": {"name": "FTWilms", "screen_name": "FTWilms"}
														}
													}
												},
												"legacy": {
													"full_text": "Reposted external clip https://t.co/demo",
													"created_at": "Fri Dec 18 12:00:00 +0000 2026"
												},
												"card": {
													"rest_id": "card://2133821692942463447",
													"legacy": {
														"name": "unified_card",
														"binding_values": [
															{
																"key": "unified_card",
																"value": {
																	"type": "STRING",
																	"string_value": "{\"type\":\"video_website\",\"components\":[\"media_2\",\"media_1\"],\"component_objects\":{\"media_1\":{\"type\":\"media\",\"data\":{\"id\":\"13_999\"}},\"media_2\":{\"type\":\"media\",\"data\":{\"id\":\"13_2117546024722157568\"}}},\"media_entities\":{\"13_2117546024722157568\":{\"id_str\":\"2117546024722157568\",\"type\":\"video\",\"media_url_https\":\"https://pbs.twimg.com/amplify_video_thumb/2117546024722157568/img/poster.jpg\",\"original_info\":{\"width\":1080,\"height\":1920},\"video_info\":{\"duration_millis\":1189349,\"variants\":[{\"content_type\":\"application/x-mpegURL\",\"url\":\"https://video.twimg.com/amplify_video/2117546024722157568/pl/master.m3u8\"},{\"bitrate\":950000,\"content_type\":\"video/mp4\",\"url\":\"https://video.twimg.com/amplify_video/2117546024722157568/vid/avc1/480x852/sd.mp4\"},{\"bitrate\":5000000,\"content_type\":\"video/mp4\",\"url\":\"https://video.twimg.com/amplify_video/2117546024722157568/vid/hevc/1080x1920/hevc.mp4\"},{\"bitrate\":4500000,\"content_type\":\"video/mp4\",\"url\":\"https://video.twimg.com/amplify_video/2117546024722157568/vid/avc1/1080x1920/euERKh4ZJj1i6UlI.mp4\"}]}},\"13_999\":{\"id_str\":\"999\",\"type\":\"video\",\"media_url_https\":\"https://pbs.twimg.com/thumb/999.jpg\",\"video_info\":{\"duration_millis\":15000,\"variants\":[{\"bitrate\":1200000,\"content_type\":\"video/mp4\",\"url\":\"https://video.twimg.com/amplify_video/999/vid/avc1/720x1280/clip2.mp4\"}]}}}}"
																}
															}
														]
													}
												}
											}
										}
									}
								}
							}
						]
					}
				]
			}
		}
	}`)

	tweets, _, _, err := ParseGraphQLTimeline(raw, true)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if len(tweets) != 1 {
		t.Fatalf("len(tweets) = %d, want 1", len(tweets))
	}
	tw := tweets[0]
	if tw.ID != "2133821692942463447" || tw.Author.ScreenName != "FTWilms" {
		t.Fatalf("unexpected tweet header: %+v", tw)
	}
	if len(tw.Media) != 2 {
		t.Fatalf("len(tw.Media) = %d, want 2 (ordered via components)", len(tw.Media))
	}
	// components=["media_2","media_1"] must place 2117546024722157568 first!
	first := tw.Media[0]
	if first.ID != "2117546024722157568" || first.Type != MediaVideo {
		t.Fatalf("first media = %+v, want video 2117546024722157568", first)
	}
	best := first.BestVariant()
	if !strings.Contains(best.URL, "/avc1/1080x1920/euERKh4ZJj1i6UlI.mp4") {
		t.Fatalf("best variant = %q, want H.264/avc1 1080x1920 preferred over HEVC", best.URL)
	}
	if best.Width != 1080 || best.Height != 1920 {
		t.Fatalf("best dimensions = %dx%d, want 1080x1920", best.Width, best.Height)
	}
	if tw.Media[1].ID != "999" {
		t.Fatalf("second media = %+v, want 999", tw.Media[1])
	}
}

func TestParseGraphQLVideoCardsAndAmplifyVMAP(t *testing.T) {
	vmapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<vmap:VMAP xmlns:vmap="http://www.iab.net/vmap-1.0" xmlns:tw="http://twitter.com/schema/videoVMapV2.xsd">
  <tw:videoVariants>
    <tw:videoVariant content_type="application/x-mpegURL" url="https%3A%2F%2Fvideo.twimg.com%2Famplify_video%2F555%2Fpl%2Fmaster.m3u8"/>
    <tw:videoVariant content_type="video/mp4" bit_rate="832000" url="https%3A%2F%2Fvideo.twimg.com%2Famplify_video%2F555%2Fvid%2F640x360%2Flow.mp4"/>
    <tw:videoVariant content_type="video/mp4" bit_rate="5120000" url="https%3A%2F%2Fvideo.twimg.com%2Famplify_video%2F555%2Fvid%2F1920x1080%2Ffhd.mp4"/>
  </tw:videoVariants>
</vmap:VMAP>`))
	}))
	defer vmapSrv.Close()

	// 1. Amplify VMAP card (map-shaped binding_values) + direct player_stream_url card.
	raw := []byte(`{
		"data": {
			"timeline": {
				"instructions": [{
					"type": "TimelineAddEntries",
					"entries": [
						{
							"entryId": "tweet-7001",
							"content": {
								"itemContent": {
									"tweet_results": {
										"result": {
											"__typename": "Tweet",
											"rest_id": "7001",
											"core": {"user_results": {"result": {"__typename": "User", "core": {"name": "Studio", "screen_name": "studio"}}}},
											"legacy": {"full_text": "Amplify VMAP clip"},
											"card": {
												"legacy": {
													"name": "amplify",
													"binding_values": {
														"amplify_content_id": {"string_value": "amp_555"},
														"amplify_url_vmap": {"string_value": "` + vmapSrv.URL + `/clip.vmap"},
														"content_duration_seconds": {"string_value": "95"},
														"player_image_large": {"image_value": {"url": "https://pbs.twimg.com/amp_poster.jpg", "width": 1920, "height": 1080}}
													}
												}
											}
										}
									}
								}
							}
						},
						{
							"entryId": "tweet-7002",
							"content": {
								"itemContent": {
									"tweet_results": {
										"result": {
											"__typename": "Tweet",
											"rest_id": "7002",
											"core": {"user_results": {"result": {"__typename": "User", "core": {"name": "Promo", "screen_name": "promo"}}}},
											"legacy": {"full_text": "Promo player stream card"},
											"card": {
												"legacy": {
													"name": "promo_video_convo",
													"binding_values": [
														{"key": "player_stream_url", "value": {"string_value": "https://video.twimg.com/amplify_video/7002/vid/1280x720/promo.mp4"}},
														{"key": "player_width", "value": {"string_value": "1280"}},
														{"key": "player_height", "value": {"string_value": "720"}}
													]
												}
											}
										}
									}
								}
							}
						}
					]
				}]
			}
		}
	}`)

	tweets, _, _, err := ParseGraphQLTimeline(raw, false)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if len(tweets) != 2 {
		t.Fatalf("len(tweets) = %d, want 2 (both PendingVMAP and direct player_stream_url preserved)", len(tweets))
	}

	if len(tweets[0].PendingVMAPs) != 1 {
		t.Fatalf("expected 1 PendingVMAP on tweet 7001, got %+v", tweets[0].PendingVMAPs)
	}
	EnrichTweetVMAP(context.Background(), vmapSrv.Client(), tweets[0])
	if len(tweets[0].PendingVMAPs) != 0 {
		t.Fatalf("PendingVMAPs should be cleared after enrichment")
	}
	if len(tweets[0].Media) != 1 || tweets[0].Media[0].BestVariant().Width != 1920 || !strings.HasSuffix(tweets[0].Media[0].BestVariant().URL, "/1920x1080/fhd.mp4") {
		t.Fatalf("unexpected enriched VMAP media: %+v", tweets[0].Media)
	}
	if tweets[0].Media[0].DurationSec != 95 || tweets[0].Media[0].ThumbnailURL != "https://pbs.twimg.com/amp_poster.jpg" {
		t.Fatalf("unexpected VMAP metadata: %+v", tweets[0].Media[0])
	}

	if len(tweets[1].Media) != 1 || !strings.HasSuffix(tweets[1].Media[0].BestVariant().URL, "/1280x720/promo.mp4") {
		t.Fatalf("unexpected direct card media: %+v", tweets[1].Media)
	}

	// 2. Verify ParseVideoConfig extracts BOTH vmapRef and direct playbackUrl fallback.
	cfgJSON := []byte(`{
		"track": {
			"contentId": "vcfg_888",
			"vmapUrl": "` + vmapSrv.URL + `/cfg.vmap",
			"playbackUrl": "https://video.twimg.com/amplify_video/888/pl/master.m3u8",
			"durationMs": 42500
		},
		"posterImage": "https://pbs.twimg.com/cfg_poster.jpg"
	}`)
	directItem, vmapRef := ParseVideoConfig(cfgJSON, "888", "author888")
	if vmapRef == nil || vmapRef.ID != "vcfg_888" || vmapRef.DurationSec != 42.5 {
		t.Fatalf("unexpected vmapRef: %+v", vmapRef)
	}
	if directItem == nil || len(directItem.Variants) != 1 || directItem.Variants[0].Container != "m3u8" {
		t.Fatalf("unexpected directItem fallback: %+v", directItem)
	}
}

func TestParseGraphQLArticleMediaAndReferencedTweetRefs(t *testing.T) {
	raw := []byte(`{
		"data": {
			"tweetResult": {
				"result": {
					"__typename": "Tweet",
					"rest_id": "8001",
					"core": {"user_results": {"result": {"__typename": "User", "core": {"name": "Writer", "screen_name": "writer"}}}},
					"note_tweet": {
						"note_tweet_results": {
							"result": {
								"text": "Full long-form note text referencing another video",
								"entity_set": {
									"urls": [
										{"expanded_url": "https://x.com/plain/status/1111111111111111111"},
										{"expanded_url": "https://x.com/orig/status/2222222222222222222/video/1"}
									]
								}
							}
						}
					},
					"legacy": {
						"full_text": "Truncated..."
					},
					"article": {
						"article_results": {
							"result": {
								"media_entities": [{
									"media_id": "art_vid_1",
									"media_info": {
										"preview_image_url": "https://pbs.twimg.com/art_thumb.jpg",
										"original_img_width": 1280,
										"original_img_height": 720,
										"duration_millis": 12000,
										"variants": [
											{"bit_rate": 2176000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/art1/vid/1280x720/art.mp4"}
										]
									}
								}]
							}
						}
					}
				}
			}
		}
	}`)

	tweets, _, _, err := ParseGraphQLTimeline(raw, true)
	if err != nil {
		t.Fatalf("ParseGraphQLTimeline failed: %v", err)
	}
	if len(tweets) != 1 {
		t.Fatalf("len(tweets) = %d, want 1", len(tweets))
	}
	tw := tweets[0]
	if tw.Text != "Full long-form note text referencing another video" {
		t.Fatalf("note_tweet full text not used: %q", tw.Text)
	}
	if len(tw.Media) != 1 || tw.Media[0].Type != MediaVideo || !strings.HasSuffix(tw.Media[0].BestVariant().URL, "/1280x720/art.mp4") {
		t.Fatalf("article video not extracted: %+v", tw.Media)
	}
	// /video/1 link must be prioritized ahead of plain /status/ link.
	if len(tw.ReferencedTweetRefs) != 2 || tw.ReferencedTweetRefs[0].TweetID != "2222222222222222222" || tw.ReferencedTweetRefs[1].TweetID != "1111111111111111111" {
		t.Fatalf("unexpected ReferencedTweetRefs order: %+v", tw.ReferencedTweetRefs)
	}
}

func TestExtractRefsChinesePunctuation(t *testing.T) {
	input := "看看这些外部转载视频：如（https://x.com/FTWilms/status/2133821692942463447），还有【https://x.com/user_a/status/1899999999999999999】和(https://twitter.com/user_b/status/1788888888888888888/video/1)。"
	refs := ExtractRefs(input)
	if len(refs) != 3 {
		t.Fatalf("len(refs) = %d, want 3: %+v", len(refs), refs)
	}
	if refs[0].TweetID != "2133821692942463447" || refs[0].ScreenName != "FTWilms" {
		t.Fatalf("refs[0] = %+v", refs[0])
	}
	if refs[1].TweetID != "1899999999999999999" || refs[1].ScreenName != "user_a" {
		t.Fatalf("refs[1] = %+v", refs[1])
	}
	if refs[2].TweetID != "1788888888888888888" || refs[2].ScreenName != "user_b" {
		t.Fatalf("refs[2] = %+v", refs[2])
	}
}

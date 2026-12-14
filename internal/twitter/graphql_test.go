package twitter

import "testing"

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

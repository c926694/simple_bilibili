package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	miniogo "github.com/minio/minio-go/v7"
)

const (
	dynamicsPath      = "/api/v1/dynamics"
	notificationsPath = "/api/v1/notifications"
)

type unreadCounts struct{ Total, Reply, Like, Follow, System int }

func (s *suite) followScenarios(ctx context.Context) error {
	path := "/api/v1/users/" + s.data.hot.idString() + "/follow"
	request := func(index int, repeated bool) error {
		var data struct {
			Following bool `json:"is_following"`
			Followers int  `json:"follower_count"`
		}
		if err := s.api.call(ctx, http.MethodPost, path, s.data.fans[index%followRequests].access, "", nil, &data); err != nil {
			return err
		}
		if repeated {
			return verify(data.Following && data.Followers == followRequests, "重复关注返回 %+v", data)
		}
		return verify(data.Following && data.Followers > 0 && data.Followers <= followRequests, "新增关注返回 %+v", data)
	}
	const notificationCount = "SELECT COUNT(*) FROM notification WHERE receiver_id = ? AND notify_type = 3"
	timing, err := s.load(ctx, "1a_follow", followRequests, 50, func(_, index int) error { return request(index, false) })
	if err != nil {
		return err
	}
	if err := s.awaitCount(ctx, "新增粉丝通知", followRequests, notificationCount, s.data.hot.id); err != nil {
		return s.assertion("1a_follow", nil, err)
	}
	if err := s.checkUnread(ctx, followRequests); err != nil {
		return s.assertion("1a_follow", nil, err)
	}
	if err := s.async("1a_follow", timing, time.Now(), followRequests); err != nil {
		return err
	}
	if err := s.assertFollowCounts(ctx, "1a_follow"); err != nil {
		return err
	}

	if _, err := s.load(ctx, "1b_repeat_follow", 500, 50, func(_, index int) error { return request(index, true) }); err != nil {
		return err
	}
	return s.assertFollowCounts(ctx, "1b_repeat_follow")
}

func (s *suite) assertFollowCounts(ctx context.Context, scene string) error {
	for _, query := range []string{
		"SELECT follower_count FROM user WHERE id = ?",
		"SELECT COUNT(*) FROM user_follow WHERE followee_id = ?",
		"SELECT COUNT(*) FROM notification WHERE receiver_id = ? AND notify_type = 3",
	} {
		if err := s.expectCount(ctx, followRequests, query, s.data.hot.id); err != nil {
			return s.assertion(scene, nil, err)
		}
	}
	err := s.checkUnread(ctx, followRequests)
	return s.assertion(scene, map[string]int{
		"follower_count": followRequests, "follow_rows": followRequests, "notifications": followRequests, "redis_unread": followRequests,
	}, err)
}

type dynamicItem struct {
	ID        int64    `json:"id,string"`
	Type      int      `json:"dynamic_type"`
	Content   string   `json:"content"`
	ImageURLs []string `json:"image_urls"`
	Author    struct {
		ID int64 `json:"id,string"`
	} `json:"author"`
}

type dynamicPage struct {
	Items      []dynamicItem `json:"items"`
	HasMore    bool          `json:"has_more"`
	NextCursor string        `json:"next_cursor"`
}

func (s *suite) dynamicScenarios(ctx context.Context) error {
	const totalPosts = regularCreators * 3
	tempImages := make([]string, totalPosts)
	var pngFile bytes.Buffer
	if err := png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		return err
	}
	for i := range tempImages {
		signed, err := s.uploadDynamicImage(ctx, s.data.creators[i%regularCreators], pngFile.Bytes())
		if err != nil {
			return err
		}
		tempImages[i] = signed
	}

	posts := make([]dynamicItem, totalPosts)
	timing, err := s.load(ctx, "2a_dynamic_publish", totalPosts, regularCreators, func(worker, index int) error {
		author := s.data.creators[worker]
		content := fmt.Sprintf("普通作者图文动态 %d", index+1)
		if err := s.publishDynamic(ctx, author, content, []string{tempImages[index]}, &posts[index]); err != nil {
			return err
		}
		item := posts[index]
		prefix := "/storage/dynamics/" + author.idString() + "/"
		return verify(len(item.ImageURLs) == 1 && strings.HasPrefix(item.ImageURLs[0], prefix), "配图地址不符 %v", item.ImageURLs)
	})
	if err != nil {
		return err
	}
	const fanoutRows = totalPosts * regularFollowers
	const inboxRows = fanoutRows + totalPosts
	if err := s.awaitCount(ctx, "普通作者写扩散", inboxRows, "SELECT COUNT(*) FROM dynamic_inbox"); err != nil {
		return s.assertion("2a_dynamic_publish", nil, err)
	}
	if err := s.async("2a_fanout", timing, time.Now(), fanoutRows); err != nil {
		return err
	}
	for _, item := range posts {
		if err := s.expectCount(ctx, regularFollowers+1, "SELECT COUNT(*) FROM dynamic_inbox WHERE dynamic_id = ?", item.ID); err != nil {
			return s.assertion("2a_dynamic_publish", nil, err)
		}
		if _, err := s.objects.StatObject(ctx, s.bucket, strings.TrimPrefix(item.ImageURLs[0], "/storage/"), miniogo.StatObjectOptions{}); err != nil {
			return s.assertion("2a_dynamic_publish", nil, err)
		}
	}
	if err := s.assertion("2a_dynamic_publish", map[string]int{
		"posts": totalPosts, "fanout_rows": fanoutRows, "inbox_rows_with_authors": inboxRows, "public_images": totalPosts,
	}, s.expectCount(ctx, totalPosts, "SELECT COUNT(*) FROM dynamic_post")); err != nil {
		return err
	}
	return s.celebrityFeed(ctx, posts)
}

func (s *suite) publishDynamic(ctx context.Context, author actor, content string, images []string, item *dynamicItem) error {
	input := struct {
		Content string   `json:"content"`
		Images  []string `json:"image_urls,omitempty"`
	}{content, images}
	if err := s.api.call(ctx, http.MethodPost, dynamicsPath, author.access, "", input, item); err != nil {
		return err
	}
	return verify(item.ID > 0 && item.Author.ID == author.id && item.Type == 2 && item.Content == content, "图文动态响应不符 %+v", *item)
}

func (s *suite) uploadDynamicImage(ctx context.Context, author actor, data []byte) (string, error) {
	var signed struct {
		URL     string            `json:"upload_url"`
		Public  string            `json:"public_url"`
		Headers map[string]string `json:"headers"`
	}
	input := map[string]any{"biz_type": "dynamic", "content_type": "image/png", "file_size": len(data)}
	if err := s.api.call(ctx, http.MethodPost, "/api/v1/uploads/image-presign", author.access, "", input, &signed); err != nil {
		return "", err
	}
	prefix := "/storage/tmp/dynamics/" + author.idString() + "/"
	if !strings.HasPrefix(signed.Public, prefix) {
		return "", fmt.Errorf("图文临时对象地址不符 %q", signed.Public)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, signed.URL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	for key, value := range signed.Headers {
		req.Header.Set(key, value)
	}
	res, err := s.api.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("MinIO 上传返回 HTTP %d", res.StatusCode)
	}
	_, err = io.Copy(io.Discard, res.Body)
	return signed.Public, err
}

func (s *suite) celebrityFeed(ctx context.Context, posts []dynamicItem) error {
	var big dynamicItem
	timing, err := s.load(ctx, "2b_celebrity_publish", 1, 1, func(_, _ int) error {
		return s.publishDynamic(ctx, s.data.big, "大账号图文动态", nil, &big)
	})
	if err != nil {
		return err
	}
	// 动态主题只有一个队列。后发动态写入其唯一粉丝的收件箱时，大账号消息已处理。
	var barrier dynamicItem
	if err := s.publishDynamic(ctx, s.data.barrier, "分发进度验证动态", nil, &barrier); err != nil {
		return err
	}
	if err := s.awaitCount(ctx, "后发动态写扩散", 1,
		"SELECT COUNT(*) FROM dynamic_inbox WHERE dynamic_id = ? AND receiver_id = ?",
		barrier.ID, s.data.fans[celebrityFollowers-1].id); err != nil {
		return err
	}
	if err := s.async("2b_skip_observed", timing, time.Now(), 0); err != nil {
		return err
	}
	if err := s.assertion("2b_celebrity_publish", map[string]int{"author_inbox_rows": 1, "follower_inbox_rows": 0},
		s.expectCount(ctx, 1, "SELECT COUNT(*) FROM dynamic_inbox WHERE dynamic_id = ?", big.ID)); err != nil {
		return err
	}

	authors := map[int64]int64{big.ID: big.Author.ID}
	for _, post := range posts {
		authors[post.ID] = post.Author.ID
	}
	path := dynamicsPath + "/feed?page_size=20"
	checkItems := func(page dynamicPage, seen map[int64]bool) error {
		for _, item := range page.Items {
			if authors[item.ID] == 0 || authors[item.ID] != item.Author.ID || seen[item.ID] {
				return fmt.Errorf("信息流包含意外或重复动态 %d", item.ID)
			}
			seen[item.ID] = true
		}
		return nil
	}
	const readers = 50
	if _, err := s.load(ctx, "2b_feed", 2000, readers, func(worker, _ int) error {
		var page dynamicPage
		if err := s.api.call(ctx, http.MethodGet, path, s.data.fans[worker].access, "", nil, &page); err != nil {
			return err
		}
		if err := verify(len(page.Items) == 20 && page.Items[0].ID == big.ID && page.HasMore && page.NextCursor != "",
			"信息流首页条数 %d 或游标不符", len(page.Items)); err != nil {
			return err
		}
		return checkItems(page, make(map[int64]bool, 20))
	}); err != nil {
		return err
	}
	var page dynamicPage
	seen := make(map[int64]bool, len(authors))
	reader := s.data.fans[0].access
	for next := path; next != ""; {
		if err := s.api.call(ctx, http.MethodGet, next, reader, "", nil, &page); err != nil {
			return err
		}
		if err := checkItems(page, seen); err != nil {
			return err
		}
		next = ""
		if page.HasMore && page.NextCursor != "" {
			next = path + "&cursor=" + url.QueryEscape(page.NextCursor)
		}
	}
	return s.assertion("2b_feed", map[string]int{"readers": readers, "merged_posts": len(seen)},
		verify(len(seen) == len(authors) && !page.HasMore && page.NextCursor == "", "归并后共 %d 条动态，期望 %d", len(seen), len(authors)))
}

type notificationPage struct {
	Total      int    `json:"total"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
	Items      []struct {
		ID   string `json:"id"`
		Type int    `json:"notify_type"`
		Read bool   `json:"is_read"`
	} `json:"items"`
}

func (s *suite) notificationScenarios(ctx context.Context) error {
	access := s.data.hot.access
	if _, err := s.load(ctx, "3a_unread", 2000, 50, func(_, _ int) error {
		var count unreadCounts
		if err := s.api.call(ctx, http.MethodGet, notificationsPath+"/unread-count", access, "", nil, &count); err != nil {
			return err
		}
		return verify(count == (unreadCounts{Total: followRequests, Follow: followRequests}), "未读数不符 %+v", count)
	}); err != nil {
		return err
	}
	if err := s.assertion("3a_unread", map[string]int{"total": followRequests, "follow": followRequests}, s.checkUnread(ctx, followRequests)); err != nil {
		return err
	}
	const (
		concurrency = 50
		size        = 20
		pages       = followRequests / size
	)
	path := fmt.Sprintf("%s?type=3&page_size=%d", notificationsPath, size)
	cursors := make([]string, concurrency)
	seen := make([]map[string]bool, concurrency)
	if _, err := s.load(ctx, "3b_notification_pages", 1000, concurrency, func(worker, index int) error {
		ordinal := (index / concurrency) % pages
		if ordinal == 0 {
			cursors[worker] = ""
			seen[worker] = make(map[string]bool, followRequests)
		}
		var page notificationPage
		if err := s.api.call(ctx, http.MethodGet, path+"&cursor="+url.QueryEscape(cursors[worker]), access, "", nil, &page); err != nil {
			return err
		}
		more := ordinal != pages-1
		if err := verify(page.Total == followRequests && len(page.Items) == size && page.HasMore == more && (page.NextCursor != "") == more,
			"通知页 %d 的条数、总数或游标不符", ordinal+1); err != nil {
			return err
		}
		for _, item := range page.Items {
			if item.ID == "" || item.Type != 3 || item.Read || seen[worker][item.ID] {
				return fmt.Errorf("通知页出现意外或重复消息 %s", item.ID)
			}
			seen[worker][item.ID] = true
		}
		cursors[worker] = page.NextCursor
		return nil
	}); err != nil {
		return err
	}
	if err := s.assertion("3b_notification_pages", map[string]int{"messages_per_sweep": followRequests, "complete_sweeps": concurrency * 2}, s.checkUnread(ctx, followRequests)); err != nil {
		return err
	}

	var first notificationPage
	if err := s.api.call(ctx, http.MethodGet, notificationsPath+"?type=3&page_size=1", access, "", nil, &first); err != nil {
		return err
	}
	if err := verify(len(first.Items) == 1, "标记已读前未找到粉丝通知"); err != nil {
		return err
	}
	for _, operation := range []struct {
		name string
		body map[string]any
		left int
	}{
		{"3c_read_one", map[string]any{"id": first.Items[0].ID}, followRequests - 1},
		{"3c_read_all", map[string]any{"all": true}, 0},
	} {
		if _, err := s.load(ctx, operation.name, 1, 1, func(_, _ int) error {
			var count unreadCounts
			if err := s.api.call(ctx, http.MethodPost, notificationsPath+"/read", access, "", operation.body, &count); err != nil {
				return err
			}
			return verify(count == (unreadCounts{Total: operation.left, Follow: operation.left}), "标记已读后计数不符 %+v", count)
		}); err != nil {
			return err
		}
		if err := s.assertion(operation.name, map[string]int{"db_unread": operation.left, "redis_unread": operation.left}, s.checkUnread(ctx, operation.left)); err != nil {
			return err
		}
	}
	return nil
}

func (s *suite) checkUnread(ctx context.Context, want int) error {
	if err := s.expectCount(ctx, want, "SELECT COUNT(*) FROM notification WHERE receiver_id = ? AND is_read = 0", s.data.hot.id); err != nil {
		return err
	}
	var count unreadCounts
	if err := s.api.call(ctx, http.MethodGet, notificationsPath+"/unread-count", s.data.hot.access, "", nil, &count); err != nil {
		return err
	}
	if err := verify(count == (unreadCounts{Total: want, Follow: want}), "未读总数和分类计数不符 %+v，期望 %d", count, want); err != nil {
		return err
	}
	fields, err := s.redis.HGetAll(ctx, "social:unread:{"+s.data.hot.idString()+"}").Result()
	if err != nil {
		return err
	}
	return verify(len(fields) == 4 && fields["3"] == fmt.Sprint(want) && fields["1"] == "0" && fields["2"] == "0" && fields["4"] == "0",
		"Redis 未读分类不符 %v", fields)
}

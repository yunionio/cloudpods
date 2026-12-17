package models

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

// EnsureDefaultLMCacheImage returns the llm_image for the configured default
// LMCache standalone image, creating it when missing.
func EnsureDefaultLMCacheImage(ctx context.Context) (*SLLMImage, error) {
	defaultImage := strings.TrimSpace(options.Options.LLMCacheDefaultImage)
	if defaultImage == "" {
		defaultImage = api.LLMCacheDefaultImage
	}
	name, label := parseImageRef(defaultImage)
	ref := name + ":" + label
	adminCred := auth.AdminCredential()

	log.Infof("ensure default lmcache llm_image %s", ref)

	image := &SLLMImage{}
	err := GetLLMImageManager().Query().
		Equals("image_name", name).
		Equals("image_label", label).
		Equals("llm_type", string(api.LLM_IMAGE_TYPE_LMCACHE)).
		First(image)
	if err == nil {
		image.SetModelManager(GetLLMImageManager(), image)
		reuseNotes := jsonutils.Marshal(map[string]string{
			"stage": "ensure_reuse",
			"ref":   ref,
			"id":    image.GetId(),
		})
		db.OpsLog.LogEvent(image, logclient.ACT_ENSURE_LMCACHE_IMAGE, reuseNotes, adminCred)
		logclient.AddActionLogWithContext(ctx, image, logclient.ACT_ENSURE_LMCACHE_IMAGE, reuseNotes, adminCred, true)
		return image, nil
	}
	if errors.Cause(err) != sql.ErrNoRows {
		return nil, errors.Wrap(err, "query default lmcache image")
	}

	isPublic := true
	input := api.LLMImageCreateInput{
		SharableVirtualResourceCreateInput: apis.SharableVirtualResourceCreateInput{
			SharableResourceBaseCreateInput: apis.SharableResourceBaseCreateInput{
				IsPublic:    &isPublic,
				PublicScope: "system",
			},
		},
		ImageName:   name,
		ImageLabel:  label,
		LLMType:     string(api.LLM_IMAGE_TYPE_LMCACHE),
		ImageSource: api.LLM_IMAGE_SOURCE_MANUAL,
	}
	input.Name = defaultLMCacheImageName(name, label)
	obj, err := db.DoCreate(GetLLMImageManager(), ctx, adminCred, nil, jsonutils.Marshal(input), adminCred)
	if err != nil {
		existing := &SLLMImage{}
		existErr := GetLLMImageManager().Query().
			Equals("image_name", name).
			Equals("image_label", label).
			Equals("llm_type", string(api.LLM_IMAGE_TYPE_LMCACHE)).
			First(existing)
		if existErr == nil {
			existing.SetModelManager(GetLLMImageManager(), existing)
			notes := jsonutils.Marshal(map[string]string{
				"stage": "ensure_reuse_race",
				"ref":   ref,
				"id":    existing.GetId(),
			})
			db.OpsLog.LogEvent(existing, logclient.ACT_ENSURE_LMCACHE_IMAGE, notes, adminCred)
			logclient.AddActionLogWithContext(ctx, existing, logclient.ACT_ENSURE_LMCACHE_IMAGE, notes, adminCred, true)
			return existing, nil
		}
		logclient.AddActionLogWithContext(ctx, &SLLMImage{}, logclient.ACT_ENSURE_LMCACHE_IMAGE, err, adminCred, false)
		return nil, errors.Wrap(err, "auto create default lmcache llm_image")
	}
	image = obj.(*SLLMImage)
	notes := jsonutils.Marshal(map[string]string{
		"stage": "ensure_created",
		"ref":   ref,
		"id":    image.GetId(),
	})
	db.OpsLog.LogEvent(image, logclient.ACT_ENSURE_LMCACHE_IMAGE, notes, adminCred)
	logclient.AddActionLogWithContext(ctx, image, logclient.ACT_ENSURE_LMCACHE_IMAGE, notes, adminCred, true)
	log.Infof("auto created default lmcache llm_image %s (%s)", ref, image.GetId())
	return image, nil
}

func defaultLMCacheImageName(imageName, label string) string {
	base := strings.Trim(sanitizeLMCacheImageLabel(label), "-")
	if base == "" {
		base = strings.Trim(sanitizeLMCacheImageLabel(imageName), "-")
	}
	if len(base) > 100 {
		base = base[:100]
	}
	sum := sha1.Sum([]byte(imageName + ":" + label))
	return fmt.Sprintf("default-lmcache-%s-%s", base, hex.EncodeToString(sum[:4]))
}

func sanitizeLMCacheImageLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

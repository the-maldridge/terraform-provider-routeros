package routeros

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// https://help.mikrotik.com/docs/pages/viewpage.action?pageId=2555971
func ResourceFile() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/file"),
		MetaId:           PropId(Id),

		"contents": {
			Type:        schema.TypeString,
			ForceNew:    true,
			Optional:    true,
			Description: "The actual content of the file",
		},
		"creation_time": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the file was created",
		},
		"last_modified": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the file was modified",
		},
		KeyName: PropName("Name of the file"),
		"package_architecture": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Architecture that package is built for. Applies only to RouterOS \".npk\" files",
		},
		"package_built_time": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the package was built. Applies only to RouterOS \".npk\" files",
		},
		"package_name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Name of the installable package. Applies only to RouterOS \".npk\" files",
		},
		"package_version": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A version of the installable package. Applies only to RouterOS \".npk\" files",
		},
		"size": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "File size in bytes",
		},
		"type": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Type of the file. For folders, the file type is the directory",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			metadata := GetMetadata(resSchema)

			id, err := dynamicIdLookup(metadata.IdType, metadata.Path, m.(Client), d)
			if err != nil {
				if err != errorNoLongerExists {
					ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
					return diag.FromErr(err)
				}

				// We inform the user that the resource no longer exists.
				d.SetId("")
				return diag.Diagnostics{
					diag.Diagnostic{
						Severity: diag.Warning,
						Summary:  errorNoLongerExists.Error(),
					},
				}
			}

			if diags := fileDelete(ctx, id, m); diags.HasError() {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
				return diags
			}

			d.SetId("")
			return nil
		},

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

const (
	// RouterOS rejects files of this size or more. For a slightly larger file, some versions close the connection.
	fileSizeLimit = 60 * 1024

	fileReadyTimeout  = 30 * time.Second
	fileReadyInterval = 100 * time.Millisecond

	// RouterOS 7.12 lists the empty file of a failed creation after up to 1 second.
	emptyFileTimeout = 2 * time.Second
)

// fileCreate creates a file and returns its ID when other commands can use the file.
func fileCreate(ctx context.Context, name, contents string, m interface{}) (string, diag.Diagnostics) {
	if len(contents) >= fileSizeLimit {
		return "", diag.Errorf("cannot create a file with %d bytes: RouterOS does not accept %d bytes or more", len(contents), fileSizeLimit)
	}

	c := m.(Client)
	file, err := CreateItem(ctx, MikrotikItem{"name": name, "contents": contents}, "/file", c)
	if err != nil {
		ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgPut, err))
		diags := diag.Errorf("cannot create a file with %d bytes: %v", len(contents), err)
		return "", append(diags, deleteEmptyFile(ctx, name, c)...)
	}

	id, err := waitForFile(ctx, file, name, len(contents), c)
	if err != nil {
		diags := diag.FromErr(err)
		if id != "" {
			diags = append(diags, fileDelete(ctx, id, m)...)
		}
		return "", diags
	}

	return id, nil
}

// waitForFile returns the ID of a new file when RouterOS lists the file with its full size. The parameter created is the
// reply to the creation of the file. After an error, the ID is empty if RouterOS did not report it.
//
// RouterOS 7.12 to 7.17 can list a new file with a delay. Until then, a certificate import does not find the file, and the
// import of a private key can report success without the key. A read of /file updates the list. The reply of the REST API
// can already be the listed file.
func waitForFile(ctx context.Context, created MikrotikItem, name string, size int, c Client) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, fileReadyTimeout)
	defer cancel()

	start := time.Now()
	id, listedSize := created.GetID(Id), created["size"]
	for pause := time.Duration(0); id == "" || listedSize != strconv.Itoa(size); pause = fileReadyInterval {
		select {
		case <-ctx.Done():
			return id, fmt.Errorf("RouterOS did not list the new file %q with its size of %d bytes within %v, the last size was %q: %w",
				name, size, time.Since(start).Round(time.Second), listedSize, ctx.Err())
		case <-time.After(pause):
		}

		listedId, currentSize, err := readFile(name, c)
		if err != nil {
			return id, err
		}
		if listedId != "" {
			id, listedSize = listedId, currentSize
		}
	}
	return id, nil
}

// readFile returns the ID and the size of a file. Both are empty if RouterOS does not list the file.
func readFile(name string, c Client) (id, size string, err error) {
	// The contents can be a private key, so they stay out of the reply.
	query := []string{".proplist=.id,size", "name=" + name}
	if c.GetTransport() == TransportAPI {
		query = []string{"=.proplist=.id,size", "?name=" + name}
	}

	var files []MikrotikItem
	if err := c.SendRequest(crudRead, &URL{Path: "/file", Query: query}, nil, &files); err != nil {
		return "", "", fmt.Errorf("cannot read the file %q: %w", name, err)
	}
	if len(files) == 0 {
		return "", "", nil
	}
	return files[0].GetID(Id), files[0]["size"], nil
}

// deleteEmptyFile deletes the empty file that RouterOS can leave when it rejects the contents of a new file.
func deleteEmptyFile(ctx context.Context, name string, c Client) diag.Diagnostics {
	ctx, cancel := context.WithTimeout(ctx, emptyFileTimeout)
	defer cancel()

	for {
		id, _, err := readFile(name, c)
		if err != nil {
			return diag.FromErr(err)
		}
		if id != "" {
			return fileDelete(ctx, id, c)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(fileReadyInterval):
		}
	}
}

func fileDelete(ctx context.Context, id string, m interface{}) diag.Diagnostics {
	if id == "" {
		return diag.FromErr(errEmptyId)
	}

	url := &URL{Path: "/file"}

	var data MikrotikItem

	if m.(Client).GetTransport() == TransportREST {
		url.Path += "/remove"
		data = MikrotikItem{".id": id}
	} else {
		url.Query = []string{"=.id=" + id}
	}

	if err := m.(Client).SendRequest(crudRemove, url, data, nil); err != nil {
		ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
		return diag.FromErr(err)
	}
	return nil
}

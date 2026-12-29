package vultr

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/vultr/govultr/v3"
)

func dataSourceVultrUser() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceVultrUserRead,
		Schema: map[string]*schema.Schema{
			"filter": dataSourceFiltersSchema(),
			"name": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"email": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"api_enabled": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"acl": {
				Type:     schema.TypeList,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Computed: true,
			},
			"service_user": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"groups": {
				Type:     schema.TypeSet,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Computed: true,
			},
			"roles": {
				Type:     schema.TypeSet,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Computed: true,
			},
		},
	}
}

func dataSourceVultrUserRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*Client).govultrClient()

	filters, filtersOk := d.GetOk("filter")

	if !filtersOk {
		return diag.Errorf("issue with filter: %v", filtersOk)
	}

	options := &govultr.ListOptions{}
	userList := []govultr.User{}
	f := buildVultrDataSourceFilter(filters.(*schema.Set))
	for {
		users, meta, _, err := client.User.List(ctx, options)
		if err != nil {
			return diag.Errorf("error getting users: %v", err)
		}

		for _, u := range users {
			// we need to convert the struct INTO a map so we can easily manipulate the data here
			sm, err := structToMap(u)
			if err != nil {
				return diag.FromErr(err)
			}

			if filterLoop(f, sm) {
				userList = append(userList, u)
			}
		}

		if meta.Links.Next == "" {
			break
		} else {
			options.Cursor = meta.Links.Next
			continue
		}
	}

	if len(userList) > 1 {
		return diag.Errorf(
			"your search returned too many results : %d. Please refine your search to be more specific",
			len(userList),
		)
	}
	if len(userList) < 1 {
		return diag.Errorf("no results were found")
	}

	d.SetId(userList[0].ID)
	if err := d.Set("name", userList[0].Name); err != nil {
		return diag.Errorf("unable to set user `name` read value: %v", err)
	}
	if err := d.Set("email", userList[0].Email); err != nil {
		return diag.Errorf("unable to set user `email` read value: %v", err)
	}
	if err := d.Set("api_enabled", userList[0].APIEnabled); err != nil {
		return diag.Errorf("unable to set user `api_enabled` read value: %v", err)
	}
	if err := d.Set("acl", userList[0].ACL); err != nil {
		return diag.Errorf("unable to set user `acl` read value: %v", err)
	}
	if err := d.Set("service_user", userList[0].ServiceUser); err != nil {
		return diag.Errorf("unable to set user `service_user` read value: %v", err)
	}

	groups, _, _, err := client.Organization.ListUserGroups(ctx, userList[0].ID, nil)
	if err != nil {
		return diag.Errorf("error getting user groups : %v", err)
	}

	var groupList []string
	for i := range groups {
		groupList = append(groupList, groups[i].ID)
	}

	if err := d.Set("groups", groupList); err != nil {
		return diag.Errorf("unable to set user `groups` read value: %v", err)
	}

	roles, _, _, err := client.Organization.ListUserRoles(ctx, d.Id(), nil)
	if err != nil {
		return diag.Errorf("error getting user roles : %v", err)
	}

	var rolesList []string
	for i := range roles.All {
		rolesList = append(rolesList, roles.All[i].ID)
	}
	if err := d.Set("roles", rolesList); err != nil {
		return diag.Errorf("unable to set user `roles` read value: %v", err)
	}

	return nil
}

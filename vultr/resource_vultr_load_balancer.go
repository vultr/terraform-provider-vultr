package vultr

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/vultr/govultr/v3"
)

const lbMissingError string = "Load Balancer Subscription ID Not Found"

func resourceVultrLoadBalancer() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourceVultrLoadBalancerCreate,
		ReadContext:   resourceVultrLoadBalancerRead,
		UpdateContext: resourceVultrLoadBalancerUpdate,
		DeleteContext: resourceVultrLoadBalancerDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},
		SchemaFunc:    resourceVultrLoadBalancerV1,
		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				Type:    resourceVultrLoadBalancerV0().CoreConfigSchema().ImpliedType(),
				Upgrade: resourceVultrLoadBalancerStateUpgradeV0ToV1,
				Version: 0,
			},
		},
	}
}

func resourceVultrLoadBalancerStateUpgradeV0ToV1(ctx context.Context, rawState map[string]interface{}, meta interface{}) (map[string]interface{}, error) { //nolint:lll
	if len(rawState) == 0 {
		return rawState, nil
	}

	client := meta.(*Client).govultrClient()

	stateGlobalRegions := []interface{}{}
	switch rawState["global_regions"].(type) {
	case []interface{}:
		stateGlobalRegions = rawState["global_regions"].([]interface{})
	}

	log.Println("[INFO] migrationg load balancer state from v0 to v1")
	lbData, _, err := client.LoadBalancer.Get(ctx, rawState["id"].(string))
	if err != nil {
		log.Println("[ERROR] unable to retrieve load balancer data from client")
		return rawState, err
	}

	newStateGlobalRegions := []map[string]interface{}{}
	for i := range lbData.GlobalRegions {
		for j := range stateGlobalRegions {
			newGlobalRegion := map[string]interface{}{}
			if stateGlobalRegions[j].(string) == lbData.GlobalRegions[i].RegionID {
				newGlobalRegion["region_id"] = lbData.GlobalRegions[i].RegionID
				newGlobalRegion["vpc_id"] = lbData.GlobalRegions[i].VPCID

				newStateGlobalRegions = append(newStateGlobalRegions, newGlobalRegion)
			}
		}
	}

	delete(rawState, "global_regions")
	rawState["global_regions"] = newStateGlobalRegions

	return rawState, nil
}

func resourceVultrLoadBalancerV1() map[string]*schema.Schema {
	schemaV0 := resourceVultrLoadBalancerV0().Schema
	schemaV1 := map[string]*schema.Schema{
		"reserved_ipv4": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
			ForceNew: true,
		},
	}

	schemaGlobalRegions := map[string]*schema.Schema{
		"global_regions": {
			Type:     schema.TypeList,
			Optional: true,
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"region_id": {
						Type:     schema.TypeString,
						Optional: true,
					},
					"vpc_id": {
						Type:     schema.TypeString,
						Optional: true,
					},
				},
			},
		},
	}

	maps.Copy(schemaV0, schemaGlobalRegions)
	maps.Copy(schemaV1, schemaV0)

	return schemaV1
}

func resourceVultrLoadBalancerV0() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"region": {
				Type:             schema.TypeString,
				ForceNew:         true,
				Required:         true,
				DiffSuppressFunc: IgnoreCase,
			},
			"label": {
				Type:     schema.TypeString,
				Optional: true,
				Default:  "",
			},
			"nodes": {
				Type:     schema.TypeInt,
				Optional: true,
				Default:  1,
			},
			"balancing_algorithm": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ValidateFunc: validation.StringInSlice([]string{"leastconn", "roundrobin"}, false),
			},
			"vpc": {
				Type:     schema.TypeString,
				Optional: true,
			},
			"ssl_redirect": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},
			"http_version": {
				Type:         schema.TypeInt,
				Optional:     true,
				ValidateFunc: validation.IntInSlice([]int{2, 3}),
			},
			"proxy_protocol": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},
			"cookie_name": {
				Type:     schema.TypeString,
				Optional: true,
			},
			"health_check": {
				Type:     schema.TypeList,
				Computed: true,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"protocol": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.StringInSlice([]string{"http", "https", "tcp"}, false),
						},
						"path": {
							Type:     schema.TypeString,
							Optional: true,
							Default:  "/",
						},
						"port": {
							Type:         schema.TypeInt,
							Required:     true,
							ValidateFunc: validation.IntBetween(1, 65535), //nolint:mnd
						},
						"check_interval": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntBetween(1, 300), //nolint:mnd
							Default:      15,
						},
						"response_timeout": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntBetween(1, 300), //nolint:mnd
							Default:      5,
						},
						"unhealthy_threshold": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntBetween(1, 300), //nolint:mnd
							Default:      5,
						},
						"healthy_threshold": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntBetween(1, 300), //nolint:mnd
							Default:      5,
						},
					},
				},
			},

			"forwarding_rules": {
				Type:     schema.TypeSet,
				Required: true,
				MinItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"frontend_protocol": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.StringInSlice([]string{"http", "https", "tcp"}, false),
						},
						"frontend_port": {
							Type:         schema.TypeInt,
							Required:     true,
							ValidateFunc: validation.IntBetween(1, 65535), //nolint:mnd
						},
						"backend_protocol": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.StringInSlice([]string{"http", "https", "tcp"}, false),
						},
						"backend_port": {
							Type:         schema.TypeInt,
							Required:     true,
							ValidateFunc: validation.IntBetween(1, 65535), //nolint:mnd
						},
						"rule_id": {
							Type:     schema.TypeString,
							Computed: true,
						},
					},
				},
			},

			"ssl": {
				Type:     schema.TypeSet,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"private_key": {
							Type:         schema.TypeString,
							Required:     true,
							Sensitive:    true,
							ValidateFunc: validation.NoZeroValues,
						},
						"certificate": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.NoZeroValues,
						},
						"chain": {
							Type:     schema.TypeString,
							Optional: true,
						},
					},
				},
			},

			"firewall_rules": {
				Type:     schema.TypeSet,
				Optional: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"port": {
							Type:         schema.TypeInt,
							Required:     true,
							ValidateFunc: validation.IntBetween(1, 65535), //nolint:mnd
						},
						"ip_type": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.StringInSlice([]string{"v4", "v6"}, false),
						},
						"source": {
							Type:     schema.TypeString,
							Required: true,
						},
						"id": {
							Type:     schema.TypeString,
							Computed: true,
						},
					},
				},
			},

			"has_ssl": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"auto_ssl_domain": {
				Type:     schema.TypeString,
				Optional: true,
			},
			"attached_instances": {
				Type:     schema.TypeList,
				Optional: true,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},
			"status": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"ipv4": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"ipv6": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"global_regions": {
				Type:     schema.TypeSet,
				Optional: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},
		},
	}
}

func resourceVultrLoadBalancerCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*Client).govultrClient()

	var healthCheck *govultr.HealthCheck
	if health, healthOk := d.GetOk("health_check"); healthOk {
		healthCheck = generateHealthCheck(health)
	} else {
		healthCheck = nil
	}

	var fwMap []govultr.ForwardingRule
	if fr, frOk := d.GetOk("forwarding_rules"); frOk {
		i := generateRules(fr)
		fwMap = i.ForwardRuleList
	} else {
		fwMap = nil
	}

	var instanceList []string
	if attachInstances, attachInstancesOk := d.GetOk("attached_instances"); attachInstancesOk {
		for _, id := range attachInstances.([]interface{}) {
			instanceList = append(instanceList, id.(string))
		}
	} else {
		instanceList = nil
	}

	var globalRegionsList []govultr.LBGlobalRegion
	if attachGlobalRegions, globalRegionsOk := d.GetOk("global_regions"); globalRegionsOk {
		regions := attachGlobalRegions.([]interface{})
		for i := range regions {
			region := regions[i].(map[string]interface{})
			globalRegionsList = append(globalRegionsList, govultr.LBGlobalRegion{
				RegionID: region["region_id"].(string),
				VPCID:    region["vpc_id"].(string),
			})
		}
	}

	var ssl *govultr.SSL
	if sslData, sslOk := d.GetOk("ssl"); sslOk {
		ssl = generateSSL(sslData)
	} else {
		ssl = nil
	}

	var autoSSL *govultr.AutoSSL
	if autoSSLDomainData, autoSSLDomainOk := d.GetOk("auto_ssl_domain"); autoSSLDomainOk {
		domain := autoSSLDomainData.(string)
		if autoSSLDomain, err := generateAutoSSL(domain); err != nil {
			return diag.Errorf("failed to parse auto SSL domain: %v", err)
		} else {
			autoSSL = autoSSLDomain
		}
	}

	cookieName, cookieOk := d.GetOk("cookie_name")
	stickySessions := &govultr.StickySessions{}
	if cookieOk {
		stickySessions.CookieName = cookieName.(string)
	} else {
		stickySessions = nil
	}

	var fwrMap []govultr.LBFirewallRule
	if firewallRules, firewallRulesOk := d.GetOk("firewall_rules"); firewallRulesOk {
		fwrMap = generateFirewallRules(firewallRules)
	} else {
		fwrMap = nil
	}

	var http2, http3 *bool
	if httpVersionValue, httpVersionOk := d.GetOk("http_version"); httpVersionOk {
		httpVersion := httpVersionValue.(int)
		switch httpVersion {
		case 2:
			http2 = govultr.BoolToBoolPtr(true)
		case 3:
			http2 = govultr.BoolToBoolPtr(true)
			http3 = govultr.BoolToBoolPtr(true)
		}
	}

	req := &govultr.LoadBalancerReq{
		Region:             d.Get("region").(string),
		Label:              d.Get("label").(string),
		Instances:          instanceList,
		HealthCheck:        healthCheck,
		StickySessions:     stickySessions,
		ForwardingRules:    fwMap,
		SSL:                ssl,
		AutoSSL:            autoSSL,
		SSLRedirect:        govultr.BoolToBoolPtr(d.Get("ssl_redirect").(bool)),
		HTTP2:              http2,
		HTTP3:              http3,
		Nodes:              d.Get("nodes").(int),
		ReservedIPV4:       d.Get("reserved_ipv4").(string),
		ProxyProtocol:      govultr.BoolToBoolPtr(d.Get("proxy_protocol").(bool)),
		BalancingAlgorithm: d.Get("balancing_algorithm").(string),
		FirewallRules:      fwrMap,
		GlobalRegions:      globalRegionsList,
	}

	if d.Get("vpc") != "" {
		req.VPC = govultr.StringToStringPtr(d.Get("vpc").(string))
	}

	lb, _, err := client.LoadBalancer.Create(ctx, req)
	if err != nil {
		return diag.Errorf("error creating load balancer: %v", err)
	}
	d.SetId(lb.ID)

	_, err = waitForLBAvailable(ctx, d, "active", []string{"pending", "installing"}, "status", meta)
	if err != nil {
		return diag.Errorf(
			"error while waiting for load balancer %v to be completed: %v", lb.ID, err)
	}

	log.Printf("[INFO] load balancer ID: %v", lb.ID)

	return resourceVultrLoadBalancerRead(ctx, d, meta)
}

func resourceVultrLoadBalancerRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*Client).govultrClient()

	lb, resp, err := client.LoadBalancer.Get(ctx, d.Id())
	if err != nil {
		if missing := checkIsMissing(resp, err, lbMissingError); missing {
			tflog.Warn(ctx, fmt.Sprintf("removing load balancer (%v) because it is gone", d.Id()))
			d.SetId("")
			return nil
		}

		return diag.Errorf("error getting load balancer: %v", err)
	}

	var rulesList []map[string]interface{}
	for _, rules := range lb.ForwardingRules {
		rule := map[string]interface{}{
			"rule_id":           rules.RuleID,
			"frontend_protocol": rules.FrontendProtocol,
			"frontend_port":     rules.FrontendPort,
			"backend_protocol":  rules.BackendProtocol,
			"backend_port":      rules.BackendPort,
		}
		rulesList = append(rulesList, rule)
	}

	if err := d.Set("forwarding_rules", rulesList); err != nil {
		return diag.Errorf("unable to set resource load_balancer `forwarding_rules` read value: %v", err)
	}

	var fwrList []map[string]interface{}
	for _, rules := range lb.FirewallRules {
		rule := map[string]interface{}{
			"id":      rules.RuleID,
			"source":  rules.Source,
			"ip_type": rules.IPType,
			"port":    rules.Port,
		}
		fwrList = append(fwrList, rule)
	}

	if err := d.Set("firewall_rules", fwrList); err != nil {
		return diag.Errorf("unable to set resource load_balancer `firewall_rules` read value: %v", err)
	}

	var hc []map[string]interface{}
	hcInfo := map[string]interface{}{
		"protocol":            lb.HealthCheck.Protocol,
		"port":                lb.HealthCheck.Port,
		"path":                lb.HealthCheck.Path,
		"check_interval":      lb.HealthCheck.CheckInterval,
		"response_timeout":    lb.HealthCheck.ResponseTimeout,
		"unhealthy_threshold": lb.HealthCheck.UnhealthyThreshold,
		"healthy_threshold":   lb.HealthCheck.HealthyThreshold,
	}
	var httpVersion int
	if lb.HTTP2 != nil && *lb.HTTP2 {
		if lb.HTTP3 != nil && *lb.HTTP3 {
			httpVersion = 3
		} else {
			httpVersion = 2
		}
	}

	hc = append(hc, hcInfo)

	if err := d.Set("health_check", hc); err != nil {
		return diag.Errorf("unable to set resource load_balancer `health_check` read value: %v", err)
	}

	globalRegions := []map[string]interface{}{}
	for i := range lb.GlobalRegions {
		region := map[string]interface{}{
			"region_id": lb.GlobalRegions[i].RegionID,
			"vpc_id":    lb.GlobalRegions[i].VPCID,
		}
		globalRegions = append(globalRegions, region)
	}

	if err := d.Set("global_regions", globalRegions); err != nil {
		return diag.Errorf("unable to set resource load_balancer `global_regions` read value: %v", err)
	}

	if err := d.Set("auto_ssl_domain", lb.AutoSSL.Domain); err != nil {
		return diag.Errorf("unable to set resource load_balancer `auto_ssl_domain` read value: %v", err)
	}
	if err := d.Set("has_ssl", lb.SSLInfo); err != nil {
		return diag.Errorf("unable to set resource load_balancer `has_ssl` read value: %v", err)
	}
	if err := d.Set("attached_instances", lb.Instances); err != nil {
		return diag.Errorf("unable to set resource load_balancer `attached_instances` read value: %v", err)
	}
	if err := d.Set("balancing_algorithm", lb.GenericInfo.BalancingAlgorithm); err != nil {
		return diag.Errorf("unable to set resource load_balancer `balancing_algorithm` read value: %v", err)
	}
	if err := d.Set("proxy_protocol", lb.GenericInfo.ProxyProtocol); err != nil {
		return diag.Errorf("unable to set resource load_balancer `proxy_protocol` read value: %v", err)
	}
	if err := d.Set("cookie_name", lb.GenericInfo.StickySessions.CookieName); err != nil {
		return diag.Errorf("unable to set resource load_balancer `cookie_name` read value: %v", err)
	}
	if err := d.Set("label", lb.Label); err != nil {
		return diag.Errorf("unable to set resource load_balancer `label` read value: %v", err)
	}
	if err := d.Set("status", lb.Status); err != nil {
		return diag.Errorf("unable to set resource load_balancer `status` read value: %v", err)
	}
	if err := d.Set("nodes", lb.Nodes); err != nil {
		return diag.Errorf("unable to set resource load_balancer `nodes` read value: %v", err)
	}
	if err := d.Set("ipv4", lb.IPV4); err != nil {
		return diag.Errorf("unable to set resource load_balancer `ipv4` read value: %v", err)
	}
	if err := d.Set("reserved_ipv4", lb.ReservedIPV4); err != nil {
		return diag.Errorf("unable to set resource load_balancer `reserved_ipv4` read value: %v", err)
	}
	if err := d.Set("ipv6", lb.IPV6); err != nil {
		return diag.Errorf("unable to set resource load_balancer `ipv6` read value: %v", err)
	}
	if err := d.Set("region", lb.Region); err != nil {
		return diag.Errorf("unable to set resource load_balancer `region` read value: %v", err)
	}
	if err := d.Set("ssl_redirect", lb.GenericInfo.SSLRedirect); err != nil {
		return diag.Errorf("unable to set resource load_balancer `ssl_redirect` read value: %v", err)
	}
	if err := d.Set("http_version", httpVersion); err != nil {
		return diag.Errorf("unable to set resource load_balancer `http_version` read value: %v", err)
	}
	if err := d.Set("vpc", lb.GenericInfo.VPC); err != nil {
		return diag.Errorf("unable to set resource load_balancer `vpc` read value: %v", err)
	}

	return nil
}

func resourceVultrLoadBalancerUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*Client).govultrClient()

	var http2, http3 *bool
	if httpVersionValue, httpVersionOk := d.GetOk("http_version"); httpVersionOk {
		httpVersion := httpVersionValue.(int)
		switch httpVersion {
		case 2:
			http2 = govultr.BoolToBoolPtr(true)
			http3 = govultr.BoolToBoolPtr(false)
		case 3:
			http2 = govultr.BoolToBoolPtr(true)
			http3 = govultr.BoolToBoolPtr(true)
		}
	}

	req := &govultr.LoadBalancerReq{
		Region:             d.Get("region").(string),
		Label:              d.Get("label").(string),
		SSLRedirect:        govultr.BoolToBoolPtr(d.Get("ssl_redirect").(bool)),
		HTTP2:              http2,
		HTTP3:              http3,
		ProxyProtocol:      govultr.BoolToBoolPtr(d.Get("proxy_protocol").(bool)),
		BalancingAlgorithm: d.Get("balancing_algorithm").(string),
	}

	if d.HasChange("nodes") {
		req.Nodes = d.Get("nodes").(int)
	}

	if d.HasChange("health_check") {
		health := d.Get("health_check")
		req.HealthCheck = generateHealthCheck(health)
	}

	if d.HasChange("ssl") {
		if sslData, sslOK := d.GetOk("ssl"); sslOK {
			ssl := generateSSL(sslData)
			req.SSL = ssl
		} else {
			log.Printf(`[INFO] Removing load balancer SSL certificate (%v)`, d.Id())
			req.SSL = nil
		}
	}
	if d.HasChange("auto_ssl_domain") {
		if autoSSLData, ok := d.GetOk("auto_ssl_domain"); ok && autoSSLData.(string) != "" {
			autoSSL, err := generateAutoSSL(autoSSLData.(string))
			if err != nil {
				return diag.Errorf("failed to parse auto SSL domain: %v", err)
			}
			req.AutoSSL = autoSSL
		} else {
			log.Printf("[INFO] Disabled load balancer auto SSL certificate (%v)", d.Id())
			if err := client.LoadBalancer.DeleteAutoSSL(ctx, d.Id()); err != nil {
				return diag.Errorf("error disabling load balancer auto SSL certificate (%v): %v", d.Id(), err)
			}
		}
	}
	if d.HasChange("forwarding_rules") {
		_, newFR := d.GetChange("forwarding_rules")

		var rules []govultr.ForwardingRule
		for _, val := range newFR.(*schema.Set).List() {
			t := val.(map[string]interface{})

			rule := govultr.ForwardingRule{
				FrontendProtocol: t["frontend_protocol"].(string),
				FrontendPort:     t["frontend_port"].(int),
				BackendProtocol:  t["backend_protocol"].(string),
				BackendPort:      t["backend_port"].(int),
			}
			rules = append(rules, rule)
		}
		req.ForwardingRules = rules
	}

	if d.HasChange("firewall_rules") {
		_, newFWR := d.GetChange("firewall_rules")

		fwList := newFWR.(*schema.Set).List()
		req.FirewallRules = []govultr.LBFirewallRule{}

		if len(fwList) != 0 {
			for _, val := range newFWR.(*schema.Set).List() {
				t := val.(map[string]interface{})
				rule := govultr.LBFirewallRule{
					Port:   t["port"].(int),
					Source: t["source"].(string),
					IPType: t["ip_type"].(string),
				}
				req.FirewallRules = append(req.FirewallRules, rule)
			}
		}
	}

	if d.HasChange("attached_instances") {
		_, newInstances := d.GetChange("attached_instances")
		log.Println(newInstances)

		var newIDs []string
		for _, v := range newInstances.([]interface{}) {
			newIDs = append(newIDs, v.(string))
		}

		req.Instances = newIDs
	}

	if d.HasChange("cookie_name") {
		stickySessions := &govultr.StickySessions{}
		cookieName := d.Get("cookie_name")

		stickySessions.CookieName = cookieName.(string)
		req.StickySessions = stickySessions
	}

	if d.HasChange("vpc") {
		req.VPC = govultr.StringToStringPtr(d.Get("vpc").(string))
	}

	if d.HasChange("global_regions") {
		_, globalRegions := d.GetChange("global_regions")

		var globalRegionsList []govultr.LBGlobalRegion
		regions := globalRegions.([]interface{})
		for i := range regions {
			region := regions[i].(map[string]interface{})
			globalRegionsList = append(globalRegionsList, govultr.LBGlobalRegion{
				RegionID: region["region_id"].(string),
				VPCID:    region["vpc_id"].(string),
			})
		}

		req.GlobalRegions = globalRegionsList
	}

	if err := client.LoadBalancer.Update(ctx, d.Id(), req); err != nil {
		return diag.Errorf("error updating load balancer generic info (%v): %v", d.Id(), err)
	}

	return resourceVultrLoadBalancerRead(ctx, d, meta)
}

func resourceVultrLoadBalancerDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*Client).govultrClient()

	log.Printf("[INFO] Deleting load balancer: %v", d.Id())

	// items we should detach before we destroy
	// instances and firewall rules are default "null" if not present in LoadBalancerReq
	detachConfig := &govultr.LoadBalancerReq{}

	if _, vpcOK := d.GetOk("vpc"); vpcOK {
		detachConfig.VPC = govultr.StringToStringPtr("")
	}

	// send update to perform detach
	if err := client.LoadBalancer.Update(ctx, d.Id(), detachConfig); err != nil {
		return diag.Errorf("error detaching VPC from load balancer before deletion (%v): %v", d.Id(), err)
	}

	//It seems the API does not reporting a completely accurate ready/active status.
	//So we retry the delete until it succeeds.
	if err := retry.RetryContext(ctx, d.Timeout(schema.TimeoutCreate)-time.Minute, func() *retry.RetryError {
		err := client.LoadBalancer.Delete(ctx, d.Id())
		if err != nil {
			if strings.Contains(err.Error(), "Load balancer is not ready.") {
				return retry.RetryableError(fmt.Errorf("deleting load balancer failed with retryable error: %s", err))
			} else {
				return retry.NonRetryableError(fmt.Errorf("deleting load balancer failed with non-retryable error: %s", err))
			}
		}
		return nil
	}); err != nil {
		return diag.Errorf("error deleting load balancer %v : %v", d.Id(), err)
	}
	return nil
}

func waitForLBAvailable(ctx context.Context, d *schema.ResourceData, target string, pending []string, attribute string, meta interface{}) (interface{}, error) { //nolint:lll
	log.Printf(
		"[INFO] Waiting for load balancer (%s) to have %s of %s",
		d.Id(), attribute, target)

	stateConf := &retry.StateChangeConf{
		Pending:        pending,
		Target:         []string{target},
		Refresh:        newLBStateRefresh(ctx, d, meta, attribute),
		Timeout:        60 * time.Minute,
		Delay:          10 * time.Second,
		MinTimeout:     5 * time.Second,
		NotFoundChecks: 60,
	}

	return stateConf.WaitForStateContext(ctx)
}

func newLBStateRefresh(ctx context.Context, d *schema.ResourceData, meta interface{}, attr string) retry.StateRefreshFunc { //nolint:lll
	client := meta.(*Client).govultrClient()
	return func() (interface{}, string, error) {
		log.Printf("[INFO] Refreshing load balancer state")

		lb, resp, err := client.LoadBalancer.Get(ctx, d.Id())
		if err != nil {
			if missing := checkIsMissing(resp, err, lbMissingError); missing {
				return nil, "", nil
			}

			return nil, "", fmt.Errorf("error retrieving lb %s ", d.Id())
		}

		if attr == "status" {
			log.Printf("[INFO] The load balancer Status is %v", lb.Status)
			return lb, lb.Status, nil
		}

		return nil, "", nil
	}
}

func generateRules(rules interface{}) *govultr.ForwardingRules {
	fwMap := &govultr.ForwardingRules{}
	for _, rule := range rules.(*schema.Set).List() {
		r := rule.(map[string]interface{})
		t := govultr.ForwardingRule{
			FrontendProtocol: r["frontend_protocol"].(string),
			FrontendPort:     r["frontend_port"].(int),
			BackendProtocol:  r["backend_protocol"].(string),
			BackendPort:      r["backend_port"].(int),
		}
		fwMap.ForwardRuleList = append(fwMap.ForwardRuleList, t)
	}
	return fwMap
}

func generateFirewallRules(rules interface{}) []govultr.LBFirewallRule {
	var fwrMap []govultr.LBFirewallRule
	for _, rule := range rules.(*schema.Set).List() {
		r := rule.(map[string]interface{})
		t := govultr.LBFirewallRule{
			Port:   r["port"].(int),
			Source: r["source"].(string),
			IPType: r["ip_type"].(string),
		}
		fwrMap = append(fwrMap, t)
	}
	return fwrMap
}

func generateHealthCheck(health interface{}) *govultr.HealthCheck {
	k := health.([]interface{})
	config := k[0].(map[string]interface{})

	return &govultr.HealthCheck{
		Protocol:           config["protocol"].(string),
		Port:               config["port"].(int),
		Path:               config["path"].(string),
		CheckInterval:      config["check_interval"].(int),
		ResponseTimeout:    config["response_timeout"].(int),
		UnhealthyThreshold: config["unhealthy_threshold"].(int),
		HealthyThreshold:   config["healthy_threshold"].(int),
	}
}

func generateSSL(sslData interface{}) *govultr.SSL {
	k := sslData.(*schema.Set).List()
	config := k[0].(map[string]interface{})

	return &govultr.SSL{
		PrivateKey:  config["private_key"].(string),
		Certificate: config["certificate"].(string),
		Chain:       config["chain"].(string),
	}
}

func generateAutoSSL(domain string) (*govultr.AutoSSL, error) {
	parsedDomain, err := url.Parse(domain)
	if err != nil || parsedDomain.Scheme != "" {
		return nil, fmt.Errorf("invalid domain %q: must not include URL scheme (http:// or https://)", domain)
	}

	hostname := parsedDomain.Hostname()
	if hostname == "" {
		hostname = domain
	}

	parts := strings.Split(hostname, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid domain %q: must contain a dot (example.com)", domain)
	}

	domainParts := parts[len(parts)-2:]
	subParts := parts[:len(parts)-2]

	return &govultr.AutoSSL{
		DomainZone: strings.Join(domainParts, "."),
		DomainSub:  strings.Join(subParts, "."),
	}, nil
}

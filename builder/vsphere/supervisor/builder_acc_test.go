// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package supervisor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/acctest"
	imgregv1 "github.com/vmware-tanzu/image-registry-operator-api/api/v1alpha1"
	vmopv1 "github.com/vmware-tanzu/vm-operator/api/v1alpha3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/vmware/packer-plugin-vsphere/testing/acceptance"
	"github.com/vmware/packer-plugin-vsphere/testing/env"
)

const (
	accWatchTimeoutSec  = 600
	accCleanupTimeout   = 5 * time.Minute
	accTeardownTimeout  = 15 * time.Minute
	accCleanupPollEvery = 2 * time.Second
)

// ---------------------------------------------------------------------------
// Shared Helpers
// ---------------------------------------------------------------------------

func supervisorExampleConfig() map[string]any {
	acc := env.AccFromEnv()
	return map[string]any{
		"kubeconfig_path":           acc.SupervisorKubeconfig,
		"supervisor_namespace":      acc.SupervisorNamespace,
		"class_name":                acc.SupervisorClass,
		"storage_class":             acc.SupervisorStorageClass,
		"image_name":                acc.SupervisorImage,
		"source_name":               acceptance.NewSupervisorSourceName(),
		"communicator":              "none",
		"keep_input_artifact":       true,
		"watch_source_timeout_sec":  accWatchTimeoutSec,
		"watch_publish_timeout_sec": accWatchTimeoutSec,
	}
}

func uniqueAccName(prefix string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		n := uint32(time.Now().UnixNano())
		b[0] = byte(n >> 24)
		b[1] = byte(n >> 16)
		b[2] = byte(n >> 8)
		b[3] = byte(n)
	}
	return prefix + hex.EncodeToString(b[:])
}

func uniqueAccImageName(name string) bool {
	return strings.HasPrefix(name, "acc-pub-") || strings.HasPrefix(name, "acc-imp-")
}

func checkBuildSucceeded(buildCommand *exec.Cmd, logfile string) error {
	if buildCommand.ProcessState != nil && buildCommand.ProcessState.ExitCode() != 0 {
		return fmt.Errorf("bad exit code; logfile: %s", logfile)
	}
	return nil
}

func supervisorKubeClient(kubeconfigPath string) (client.Client, error) {
	return InitKubeClientFunc(&StepConnectSupervisor{
		Config: &ConnectSupervisorConfig{KubeconfigPath: kubeconfigPath},
	})
}

func requireSupervisorKubeconfig(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("supervisor kubeconfig %q: %v", path, err)
	}
}

func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), accTeardownTimeout)
}

func deleteIfExists(ctx context.Context, c client.Client, obj client.Object) error {
	if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func deleteAndWait(ctx context.Context, c client.Client, obj client.Object) error {
	if err := deleteIfExists(ctx, c, obj); err != nil {
		return err
	}
	return waitUntilNotFound(ctx, c, obj)
}

func waitUntilNotFound(ctx context.Context, c client.Client, obj client.Object) error {
	key := client.ObjectKeyFromObject(obj)
	deadline := time.Now().Add(accCleanupTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	for {
		fresh := obj.DeepCopyObject().(client.Object)
		err := c.Get(ctx, key, fresh)
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %T %q to be deleted", obj, key.Name)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for %T %q to be deleted: %v", obj, key.Name, ctx.Err())
		case <-time.After(accCleanupPollEvery):
		}
	}
}

func objectMeta(name, namespace string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: namespace}
}

type supervisorAccResources struct {
	kubeconfig        string
	namespace         string
	sourceName        string
	publishLocation   string
	publishImageName  string
	importLocation    string
	importImageName   string
	importRequestName string
}

func teardownSupervisor(r supervisorAccResources) error {
	c, err := supervisorKubeClient(r.kubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	ctx, cancel := cleanupContext()
	defer cancel()
	foreignErr := refuseForeignSource(ctx, c, r.namespace, r.sourceName)
	meta := objectMeta(r.sourceName, r.namespace)

	var errs []error
	if foreignErr != nil {
		errs = append(errs, foreignErr)
	} else {
		if err := deleteAndWait(ctx, c, &vmopv1.VirtualMachineService{ObjectMeta: meta}); err != nil {
			errs = append(errs, fmt.Errorf("delete VirtualMachineService %q: %v", r.sourceName, err))
		}
		if err := deleteAndWait(ctx, c, &vmopv1.VirtualMachine{ObjectMeta: meta}); err != nil {
			errs = append(errs, fmt.Errorf("delete VirtualMachine %q: %v", r.sourceName, err))
		}
		if err := deleteAndWait(ctx, c, &corev1.Secret{ObjectMeta: meta}); err != nil {
			errs = append(errs, fmt.Errorf("delete Secret %q: %v", r.sourceName, err))
		}
		if err := deleteAndWait(ctx, c, &corev1.PersistentVolumeClaim{ObjectMeta: meta}); err != nil {
			errs = append(errs, fmt.Errorf("delete PersistentVolumeClaim %q: %v", r.sourceName, err))
		}
	}

	if r.publishImageName != "" {
		if err := deleteLibraryImage(ctx, c, r, r.publishLocation, r.publishImageName, "", foreignErr == nil); err != nil {
			errs = append(errs, err)
		}
	}
	if foreignErr == nil {
		if err := deleteAndWait(ctx, c, &vmopv1.VirtualMachinePublishRequest{ObjectMeta: meta}); err != nil {
			errs = append(errs, fmt.Errorf("delete VirtualMachinePublishRequest %q: %v", r.sourceName, err))
		}
	}
	if r.importImageName != "" {
		if err := deleteLibraryImage(ctx, c, r, r.importLocation, r.importImageName, r.importRequestName, false); err != nil {
			errs = append(errs, err)
		}
	}
	if r.importRequestName != "" {
		if err := deleteAndWait(ctx, c, &imgregv1.ContentLibraryItemImportRequest{
			ObjectMeta: objectMeta(r.importRequestName, r.namespace),
		}); err != nil {
			errs = append(errs, fmt.Errorf("delete ContentLibraryItemImportRequest %q: %v", r.importRequestName, err))
		}
	}
	return errors.Join(errs...)
}

func refuseForeignSource(ctx context.Context, c client.Client, namespace, sourceName string) error {
	vm := &vmopv1.VirtualMachine{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: sourceName}, vm)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get VirtualMachine %q before cleanup: %v", sourceName, err)
	}
	if vm.Labels[VMSelectorLabelKey] != sourceName {
		return fmt.Errorf("refusing to clean up %q: VirtualMachine is missing label %s=%s", sourceName, VMSelectorLabelKey, sourceName)
	}
	return nil
}

func cleanupSupervisorTest(t *testing.T, r supervisorAccResources) {
	t.Helper()
	t.Cleanup(func() {
		if err := teardownSupervisor(r); err != nil {
			t.Errorf("supervisor ACC teardown: %v", err)
		}
		if err := assertSupervisorGone(r); err != nil {
			t.Errorf("supervisor ACC leftovers: %v", err)
		}
	})
}

func assertSupervisorGone(r supervisorAccResources) error {
	c, err := supervisorKubeClient(r.kubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	ctx, cancel := cleanupContext()
	defer cancel()
	var errs []error
	for _, obj := range []client.Object{
		&vmopv1.VirtualMachine{ObjectMeta: objectMeta(r.sourceName, r.namespace)},
		&vmopv1.VirtualMachineService{ObjectMeta: objectMeta(r.sourceName, r.namespace)},
		&corev1.Secret{ObjectMeta: objectMeta(r.sourceName, r.namespace)},
		&corev1.PersistentVolumeClaim{ObjectMeta: objectMeta(r.sourceName, r.namespace)},
		&vmopv1.VirtualMachinePublishRequest{ObjectMeta: objectMeta(r.sourceName, r.namespace)},
	} {
		if err := assertNotFound(ctx, c, obj); err != nil {
			errs = append(errs, err)
		}
	}
	if r.publishImageName != "" {
		found, err := libraryImageExists(ctx, c, r, r.publishLocation, r.publishImageName, "", true)
		if err != nil {
			errs = append(errs, err)
		} else if found {
			errs = append(errs, fmt.Errorf("published image %q still present in content library %q", r.publishImageName, r.publishLocation))
		}
		if err := assertNoACCImageLeftovers(ctx, c, r.namespace, r.publishImageName); err != nil {
			errs = append(errs, err)
		}
	}
	if r.importRequestName != "" {
		if err := assertNotFound(ctx, c, &imgregv1.ContentLibraryItemImportRequest{
			ObjectMeta: objectMeta(r.importRequestName, r.namespace),
		}); err != nil {
			errs = append(errs, err)
		}
	}
	if r.importImageName != "" {
		found, err := libraryImageExists(ctx, c, r, r.importLocation, r.importImageName, r.importRequestName, false)
		if err != nil {
			errs = append(errs, err)
		} else if found {
			errs = append(errs, fmt.Errorf("imported image %q still present in content library %q", r.importImageName, r.importLocation))
		}
		if err := assertNoACCImageLeftovers(ctx, c, r.namespace, r.importImageName); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func assertNotFound(ctx context.Context, c client.Client, obj client.Object) error {
	key := client.ObjectKeyFromObject(obj)
	fresh := obj.DeepCopyObject().(client.Object)
	err := c.Get(ctx, key, fresh)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get %T %q: %v", obj, key.Name, err)
	}
	return fmt.Errorf("%T %q still exists after teardown", obj, key.Name)
}

func checkSourceVM(acc env.AccConfig, sourceName, wantImage string) error {
	c, err := supervisorKubeClient(acc.SupervisorKubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	ctx := context.Background()

	vm := &vmopv1.VirtualMachine{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: acc.SupervisorNamespace, Name: sourceName}, vm); err != nil {
		return fmt.Errorf("source VirtualMachine %q: %v", sourceName, err)
	}
	if vm.Labels[VMSelectorLabelKey] != sourceName {
		return fmt.Errorf("source VirtualMachine %q label %s: got %q, want %q", sourceName, VMSelectorLabelKey, vm.Labels[VMSelectorLabelKey], sourceName)
	}
	if vm.Spec.ClassName != acc.SupervisorClass {
		return fmt.Errorf("class_name: got %q, want %q", vm.Spec.ClassName, acc.SupervisorClass)
	}
	if vm.Spec.StorageClass != acc.SupervisorStorageClass {
		return fmt.Errorf("storage_class: got %q, want %q", vm.Spec.StorageClass, acc.SupervisorStorageClass)
	}
	if wantImage != "" {
		if err := checkVMImage(ctx, c, acc.SupervisorNamespace, vm, wantImage); err != nil {
			return err
		}
	} else if vm.Spec.ImageName == "" && (vm.Spec.Image == nil || vm.Spec.Image.Name == "") {
		return fmt.Errorf("source VirtualMachine %q has no image", sourceName)
	}
	if err := checkVMReady(vm); err != nil {
		return err
	}

	svc := &vmopv1.VirtualMachineService{}
	err = c.Get(ctx, client.ObjectKey{Namespace: acc.SupervisorNamespace, Name: sourceName}, svc)
	if err == nil {
		return fmt.Errorf("VirtualMachineService %q exists; communicator none should not create one", sourceName)
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("get VirtualMachineService %q: %v", sourceName, err)
	}
	return nil
}

func checkVMReady(vm *vmopv1.VirtualMachine) error {
	if vm.Status.PowerState != vmopv1.VirtualMachinePowerStateOn {
		return fmt.Errorf("source VirtualMachine %q power state: got %q, want %q", vm.Name, vm.Status.PowerState, vmopv1.VirtualMachinePowerStateOn)
	}
	if vm.Status.Network == nil || vm.Status.Network.PrimaryIP4 == "" {
		return fmt.Errorf("source VirtualMachine %q is not ready: missing primary IPv4", vm.Name)
	}
	return nil
}

func checkVMImage(ctx context.Context, c client.Client, namespace string, vm *vmopv1.VirtualMachine, want string) error {
	candidates := []string{vm.Spec.ImageName}
	if vm.Spec.Image != nil {
		candidates = append(candidates, vm.Spec.Image.Name)
	}
	for _, name := range candidates {
		if name == "" {
			continue
		}
		if name == want {
			return nil
		}
		if display, err := imageDisplayName(ctx, c, namespace, name); err == nil && display == want {
			return nil
		}
	}
	return fmt.Errorf("source VirtualMachine %q image: got spec.imageName=%q, want %q", vm.Name, vm.Spec.ImageName, want)
}

func imageDisplayName(ctx context.Context, c client.Client, namespace, name string) (string, error) {
	vmi := &vmopv1.VirtualMachineImage{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, vmi); err == nil {
		if vmi.Status.Name != "" {
			return vmi.Status.Name, nil
		}
		return vmi.Name, nil
	} else if !apierrors.IsNotFound(err) {
		return "", err
	}

	cvmi := &vmopv1.ClusterVirtualMachineImage{}
	if err := c.Get(ctx, client.ObjectKey{Name: name}, cvmi); err != nil {
		return "", err
	}
	if cvmi.Status.Name != "" {
		return cvmi.Status.Name, nil
	}
	return cvmi.Name, nil
}

func checkSourceImageOVF(acc env.AccConfig, imageName string) error {
	c, err := supervisorKubeClient(acc.SupervisorKubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	ctx := context.Background()
	imgType, err := imageType(ctx, c, acc.SupervisorNamespace, imageName)
	if err != nil {
		return err
	}
	if !strings.EqualFold(imgType, "OVF") {
		return fmt.Errorf("source image %q type: got %q, want OVF", imageName, imgType)
	}
	return nil
}

func imageType(ctx context.Context, c client.Client, namespace, name string) (string, error) {
	vmi := &vmopv1.VirtualMachineImage{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, vmi); err == nil {
		return vmi.Status.Type, nil
	} else if !apierrors.IsNotFound(err) {
		return "", err
	}

	cvmi := &vmopv1.ClusterVirtualMachineImage{}
	if err := c.Get(ctx, client.ObjectKey{Name: name}, cvmi); err == nil {
		return cvmi.Status.Type, nil
	} else if !apierrors.IsNotFound(err) {
		return "", err
	}

	vmis := &vmopv1.VirtualMachineImageList{}
	if err := c.List(ctx, vmis, client.InNamespace(namespace)); err != nil {
		return "", fmt.Errorf("list VirtualMachineImage: %v", err)
	}
	for i := range vmis.Items {
		if vmis.Items[i].Status.Name == name {
			return vmis.Items[i].Status.Type, nil
		}
	}

	cvmIs := &vmopv1.ClusterVirtualMachineImageList{}
	if err := c.List(ctx, cvmIs); err != nil {
		return "", fmt.Errorf("list ClusterVirtualMachineImage: %v", err)
	}
	for i := range cvmIs.Items {
		if cvmIs.Items[i].Status.Name == name || cvmIs.Items[i].Name == name {
			return cvmIs.Items[i].Status.Type, nil
		}
	}
	return "", fmt.Errorf("source image %q not found", name)
}

func importImageTypeFromURL(rawURL string) string {
	path := rawURL
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".iso"):
		return "iso"
	case strings.HasSuffix(lower, ".ovf"), strings.HasSuffix(lower, ".ova"):
		return "ovf"
	default:
		return ""
	}
}

func checkLibraryImagePresent(acc env.AccConfig, r supervisorAccResources, library, displayName string) error {
	c, err := supervisorKubeClient(acc.SupervisorKubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	found, err := libraryImageExists(context.Background(), c, r, library, displayName, "", true)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("image %q not found in content library %q", displayName, library)
	}
	return nil
}

func checkLibraryImageGone(acc env.AccConfig, r supervisorAccResources, library, displayName string) error {
	c, err := supervisorKubeClient(acc.SupervisorKubeconfig)
	if err != nil {
		return fmt.Errorf("cannot create supervisor client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), accCleanupTimeout)
	defer cancel()
	return waitLibraryImageGone(ctx, c, r, library, displayName, r.importRequestName, false, "", "")
}

func waitLibraryImageGone(ctx context.Context, c client.Client, r supervisorAccResources, library, displayName, importRequestName string, publishRequest bool, itemName, vmiName string) error {
	deadline := time.Now().Add(accCleanupTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	for {
		found, err := libraryImageExists(ctx, c, r, library, displayName, importRequestName, publishRequest)
		if err != nil {
			return err
		}
		namedGone, namedErr := namedLibraryObjectsGone(ctx, c, r.namespace, itemName, vmiName)
		if namedErr != nil {
			return namedErr
		}
		if !found && namedGone {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for image %q to leave content library %q", displayName, library)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for image %q to leave content library %q: %v", displayName, library, ctx.Err())
		case <-time.After(accCleanupPollEvery):
		}
	}
}

func realizedVMIName(itemName string) string {
	if strings.HasPrefix(itemName, "clitem-") {
		return strings.Replace(itemName, "clitem-", "vmi-", 1)
	}
	return ""
}

func namedLibraryObjectsGone(ctx context.Context, c client.Client, namespace, itemName, vmiName string) (bool, error) {
	if itemName != "" {
		item, err := getLibraryItem(ctx, c, namespace, itemName)
		if err != nil {
			return false, err
		}
		if item != nil {
			return false, nil
		}
	}
	if vmiName != "" {
		vmi, err := getVMI(ctx, c, namespace, vmiName)
		if err != nil {
			return false, err
		}
		if vmi != nil {
			return false, nil
		}
	}
	return true, nil
}

func assertNoACCImageLeftovers(ctx context.Context, c client.Client, namespace, displayName string) error {
	items := &imgregv1.ContentLibraryItemList{}
	if err := c.List(ctx, items, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list ContentLibraryItem: %v", err)
	}
	for i := range items.Items {
		if items.Items[i].Status.Name == displayName {
			return fmt.Errorf("ContentLibraryItem %q still present for image %q", items.Items[i].Name, displayName)
		}
	}

	vmis := &vmopv1.VirtualMachineImageList{}
	if err := c.List(ctx, vmis, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list VirtualMachineImage: %v", err)
	}
	for i := range vmis.Items {
		if vmis.Items[i].Status.Name == displayName || vmis.Items[i].Name == displayName {
			return fmt.Errorf("VirtualMachineImage %q still present for image %q", vmis.Items[i].Name, displayName)
		}
	}
	return nil
}

func libraryImageExists(ctx context.Context, c client.Client, r supervisorAccResources, library, displayName, importRequestName string, publishRequest bool) (bool, error) {
	itemName, vmiName, err := resolveLibraryImage(ctx, c, r, library, displayName, importRequestName, publishRequest)
	if err != nil {
		return false, err
	}
	return itemName != "" || vmiName != "", nil
}

func findLibraryImage(ctx context.Context, c client.Client, namespace, library, displayName string) (itemName, vmiName string, err error) {
	item, itemName, err := findLibraryItem(ctx, c, namespace, library, displayName)
	if err != nil {
		return "", "", err
	}

	vmis := &vmopv1.VirtualMachineImageList{}
	if err := c.List(ctx, vmis, client.InNamespace(namespace)); err != nil {
		return "", "", fmt.Errorf("list VirtualMachineImage: %v", err)
	}
	for i := range vmis.Items {
		vmi := vmis.Items[i]
		if vmiMatchesLibraryImage(vmi, library, displayName, item) {
			vmiName = vmi.Name
			break
		}
	}
	return itemName, vmiName, nil
}

func findLibraryItem(ctx context.Context, c client.Client, namespace, library, displayName string) (*imgregv1.ContentLibraryItem, string, error) {
	items := &imgregv1.ContentLibraryItemList{}
	if err := c.List(ctx, items, client.InNamespace(namespace)); err != nil {
		return nil, "", fmt.Errorf("list ContentLibraryItem: %v", err)
	}
	for i := range items.Items {
		candidate := items.Items[i]
		if itemMatchesLibraryImage(candidate, library, displayName) {
			item := candidate
			return &item, candidate.Name, nil
		}
	}
	return nil, "", nil
}

func itemMatchesLibraryImage(item imgregv1.ContentLibraryItem, library, displayName string) bool {
	if item.Status.Name != displayName {
		return false
	}
	if library == "" {
		return true
	}
	if item.Status.ContentLibraryRef != nil && item.Status.ContentLibraryRef.Name != "" {
		return item.Status.ContentLibraryRef.Name == library
	}
	return uniqueAccImageName(displayName)
}

func vmiMatchesLibraryImage(vmi vmopv1.VirtualMachineImage, library, displayName string, item *imgregv1.ContentLibraryItem) bool {
	if item != nil {
		if vmi.Status.ProviderItemID != "" && string(item.Spec.UUID) == vmi.Status.ProviderItemID {
			return true
		}
		if vmi.Name == strings.Replace(item.Name, "clitem-", "vmi-", 1) {
			return true
		}
	}
	if vmi.Name != displayName && vmi.Status.Name != displayName {
		return false
	}
	if library == "" {
		return true
	}
	if vmi.Spec.ProviderRef != nil && vmi.Spec.ProviderRef.Name != "" {
		return vmi.Spec.ProviderRef.Name == library
	}
	return uniqueAccImageName(displayName)
}

func resolveLibraryImage(ctx context.Context, c client.Client, r supervisorAccResources, library, displayName, importRequestName string, publishRequest bool) (itemName, vmiName string, err error) {
	itemName, vmiName, err = findLibraryImage(ctx, c, r.namespace, library, displayName)
	if err != nil {
		return "", "", err
	}

	if itemName == "" && importRequestName != "" {
		refName, refErr := importRequestItemName(ctx, c, r.namespace, importRequestName)
		if refErr != nil {
			return "", "", refErr
		}
		if refName != "" {
			item, getErr := getLibraryItem(ctx, c, r.namespace, refName)
			if getErr != nil {
				return "", "", getErr
			}
			if item != nil {
				if err := refuseForeignLibraryItem(item, library, displayName); err != nil {
					return "", "", err
				}
				itemName = item.Name
			}
		}
	}

	if vmiName == "" && publishRequest && r.sourceName != "" {
		imageName, reqErr := publishRequestImageName(ctx, c, r.namespace, r.sourceName)
		if reqErr != nil {
			return "", "", reqErr
		}
		if imageName != "" {
			vmi, getErr := getVMI(ctx, c, r.namespace, imageName)
			if getErr != nil {
				return "", "", getErr
			}
			if vmi != nil {
				if err := refuseForeignVMI(vmi, library, displayName); err != nil {
					return "", "", err
				}
				vmiName = vmi.Name
			}
		}
	}

	if itemName != "" && vmiName == "" {
		item, getErr := getLibraryItem(ctx, c, r.namespace, itemName)
		if getErr != nil {
			return "", "", getErr
		}
		if item != nil {
			_, matchedVMI, findErr := findLibraryImage(ctx, c, r.namespace, library, displayName)
			if findErr != nil {
				return "", "", findErr
			}
			if matchedVMI != "" {
				vmiName = matchedVMI
			} else {
				vmis := &vmopv1.VirtualMachineImageList{}
				if err := c.List(ctx, vmis, client.InNamespace(r.namespace)); err != nil {
					return "", "", fmt.Errorf("list VirtualMachineImage: %v", err)
				}
				for i := range vmis.Items {
					if vmiMatchesLibraryImage(vmis.Items[i], library, displayName, item) {
						vmiName = vmis.Items[i].Name
						break
					}
				}
			}
		}
	}
	return itemName, vmiName, nil
}

func importRequestItemName(ctx context.Context, c client.Client, namespace, requestName string) (string, error) {
	req := &imgregv1.ContentLibraryItemImportRequest{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: requestName}, req)
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get ContentLibraryItemImportRequest %q: %v", requestName, err)
	}
	if req.Status.ItemRef == nil {
		return "", nil
	}
	return req.Status.ItemRef.Name, nil
}

func publishRequestImageName(ctx context.Context, c client.Client, namespace, requestName string) (string, error) {
	req := &vmopv1.VirtualMachinePublishRequest{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: requestName}, req)
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get VirtualMachinePublishRequest %q: %v", requestName, err)
	}
	return req.Status.ImageName, nil
}

func getLibraryItem(ctx context.Context, c client.Client, namespace, name string) (*imgregv1.ContentLibraryItem, error) {
	item := &imgregv1.ContentLibraryItem{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, item)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ContentLibraryItem %q: %v", name, err)
	}
	return item, nil
}

func getVMI(ctx context.Context, c client.Client, namespace, name string) (*vmopv1.VirtualMachineImage, error) {
	vmi := &vmopv1.VirtualMachineImage{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, vmi)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get VirtualMachineImage %q: %v", name, err)
	}
	return vmi, nil
}

func refuseForeignLibraryItem(item *imgregv1.ContentLibraryItem, library, displayName string) error {
	if item.Status.Name != "" && item.Status.Name != displayName {
		return fmt.Errorf("refusing to delete ContentLibraryItem %q: display name %q, want %q", item.Name, item.Status.Name, displayName)
	}
	if library != "" && item.Status.ContentLibraryRef != nil && item.Status.ContentLibraryRef.Name != "" && item.Status.ContentLibraryRef.Name != library {
		return fmt.Errorf("refusing to delete ContentLibraryItem %q: library %q, want %q", item.Name, item.Status.ContentLibraryRef.Name, library)
	}
	return nil
}

func refuseForeignVMI(vmi *vmopv1.VirtualMachineImage, library, displayName string) error {
	if vmi.Status.Name != "" && vmi.Status.Name != displayName && vmi.Name != displayName {
		return fmt.Errorf("refusing to delete VirtualMachineImage %q: display name %q, want %q", vmi.Name, vmi.Status.Name, displayName)
	}
	if library != "" && vmi.Spec.ProviderRef != nil && vmi.Spec.ProviderRef.Name != "" && vmi.Spec.ProviderRef.Name != library {
		return fmt.Errorf("refusing to delete VirtualMachineImage %q: library %q, want %q", vmi.Name, vmi.Spec.ProviderRef.Name, library)
	}
	return nil
}

func deleteLibraryImage(ctx context.Context, c client.Client, r supervisorAccResources, library, displayName, importRequestName string, publishRequest bool) error {
	itemName, vmiName, err := resolveLibraryImage(ctx, c, r, library, displayName, importRequestName, publishRequest)
	if err != nil {
		return err
	}
	if vmiName == "" {
		vmiName = realizedVMIName(itemName)
	}
	if itemName != "" {
		item, getErr := getLibraryItem(ctx, c, r.namespace, itemName)
		if getErr != nil {
			return getErr
		}
		if item != nil {
			if err := refuseForeignLibraryItem(item, library, displayName); err != nil {
				return err
			}
			if err := deleteIfExists(ctx, c, &imgregv1.ContentLibraryItem{
				ObjectMeta: objectMeta(itemName, r.namespace),
			}); err != nil {
				return fmt.Errorf("delete ContentLibraryItem %q: %v", itemName, err)
			}
		}
	}
	if err := waitLibraryImageGone(ctx, c, r, library, displayName, importRequestName, publishRequest, itemName, vmiName); err == nil {
		return nil
	}

	itemName, foundVMI, findErr := resolveLibraryImage(ctx, c, r, library, displayName, importRequestName, publishRequest)
	if findErr != nil {
		return findErr
	}
	if foundVMI != "" {
		vmiName = foundVMI
	}
	if itemName != "" || vmiName == "" {
		return fmt.Errorf("timed out waiting for image %q to leave content library %q", displayName, library)
	}

	vmi, getErr := getVMI(ctx, c, r.namespace, vmiName)
	if getErr != nil {
		return getErr
	}
	if vmi != nil {
		if err := refuseForeignVMI(vmi, library, displayName); err != nil {
			return err
		}
	}

	// The library item is the source of truth. If the realized image remains
	// after the item is gone, delete the VirtualMachineImage and wait again.
	if err := deleteIfExists(ctx, c, &vmopv1.VirtualMachineImage{
		ObjectMeta: objectMeta(vmiName, r.namespace),
	}); err != nil {
		return fmt.Errorf("delete VirtualMachineImage %q: %v", vmiName, err)
	}
	return waitLibraryImageGone(ctx, c, r, library, displayName, importRequestName, publishRequest, itemName, vmiName)
}

func resourcesFromConfig(config map[string]any) supervisorAccResources {
	acc := env.AccFromEnv()
	r := supervisorAccResources{
		kubeconfig: acc.SupervisorKubeconfig,
		namespace:  acc.SupervisorNamespace,
		sourceName: config["source_name"].(string),
	}
	if v, ok := config["publish_location_name"].(string); ok {
		r.publishLocation = v
	}
	if v, ok := config["publish_image_name"].(string); ok {
		r.publishImageName = v
	}
	if v, ok := config["import_target_location_name"].(string); ok {
		r.importLocation = v
	}
	if v, ok := config["import_target_image_name"].(string); ok {
		r.importImageName = v
	}
	if v, ok := config["import_request_name"].(string); ok {
		r.importRequestName = v
	}
	return r
}

// ---------------------------------------------------------------------------
// Matrix A — Core source VM from an existing OVF image
// ---------------------------------------------------------------------------

func TestAccSupervisorBuilder_MatrixA(t *testing.T) {
	acceptance.RequireAcceptance(t)
	acc := env.AccFromEnv()
	acceptance.RequireSupervisor(t, acc)
	requireSupervisorKubeconfig(t, acc.SupervisorKubeconfig)

	if err := checkSourceImageOVF(acc, acc.SupervisorImage); err != nil {
		t.Fatal(err)
	}

	config := supervisorExampleConfig()
	sourceName := config["source_name"].(string)
	resources := resourcesFromConfig(config)
	cleanupSupervisorTest(t, resources)

	testCase := &acctest.PluginTestCase{
		Name:     "vsphere-supervisor-matrix-a",
		Template: acceptance.RenderConfig("vsphere-supervisor", config),
		Check: func(buildCommand *exec.Cmd, logfile string) error {
			if err := checkBuildSucceeded(buildCommand, logfile); err != nil {
				return err
			}
			return checkSourceVM(acc, sourceName, acc.SupervisorImage)
		},
	}
	acctest.TestPlugin(t, testCase)
}

// ---------------------------------------------------------------------------
// Matrix B — Publish the source VM to a content library
// ---------------------------------------------------------------------------

func TestAccSupervisorBuilder_MatrixB(t *testing.T) {
	acceptance.RequireAcceptance(t)
	acc := env.AccFromEnv()
	acceptance.RequireSupervisor(t, acc)
	acceptance.RequireSupervisorPublish(t, acc)
	requireSupervisorKubeconfig(t, acc.SupervisorKubeconfig)

	if err := checkSourceImageOVF(acc, acc.SupervisorImage); err != nil {
		t.Fatal(err)
	}

	config := supervisorExampleConfig()
	config["publish_location_name"] = acc.SupervisorPublishLocation
	config["publish_image_name"] = uniqueAccName("acc-pub-")
	sourceName := config["source_name"].(string)
	publishImageName := config["publish_image_name"].(string)
	resources := resourcesFromConfig(config)
	cleanupSupervisorTest(t, resources)

	testCase := &acctest.PluginTestCase{
		Name:     "vsphere-supervisor-matrix-b",
		Template: acceptance.RenderConfig("vsphere-supervisor", config),
		Check: func(buildCommand *exec.Cmd, logfile string) error {
			if err := checkBuildSucceeded(buildCommand, logfile); err != nil {
				return err
			}
			if err := checkSourceVM(acc, sourceName, acc.SupervisorImage); err != nil {
				return err
			}
			return checkLibraryImagePresent(acc, resources, acc.SupervisorPublishLocation, publishImageName)
		},
	}
	acctest.TestPlugin(t, testCase)
}

// ---------------------------------------------------------------------------
// Matrix C — Import an image, deploy from it, and clean the imported image
// ---------------------------------------------------------------------------

func TestAccSupervisorBuilder_MatrixC(t *testing.T) {
	acceptance.RequireAcceptance(t)
	acc := env.AccFromEnv()
	acceptance.RequireSupervisor(t, acc)
	acceptance.RequireSupervisorImport(t, acc)
	requireSupervisorKubeconfig(t, acc.SupervisorKubeconfig)
	if importImageTypeFromURL(acc.SupervisorImportURL) == "iso" {
		t.Fatal("VSPHERE_SUPERVISOR_IMPORT_URL must be an OVF or OVA image")
	}

	config := supervisorExampleConfig()
	delete(config, "image_name")
	config["import_source_url"] = acc.SupervisorImportURL
	config["import_target_location_name"] = acc.SupervisorImportLocation
	config["import_target_image_name"] = uniqueAccName("acc-imp-")
	config["import_request_name"] = uniqueAccName("acc-impreq-")
	config["clean_imported_image"] = true
	config["watch_import_timeout_sec"] = accWatchTimeoutSec
	if imageType := importImageTypeFromURL(acc.SupervisorImportURL); imageType != "" {
		config["import_target_image_type"] = imageType
	}
	if acc.SupervisorImportCACert != "" {
		config["import_source_ssl_certificate"] = acc.SupervisorImportCACert
	}
	sourceName := config["source_name"].(string)
	importImageName := config["import_target_image_name"].(string)
	resources := resourcesFromConfig(config)
	cleanupSupervisorTest(t, resources)

	testCase := &acctest.PluginTestCase{
		Name:     "vsphere-supervisor-matrix-c",
		Template: acceptance.RenderConfig("vsphere-supervisor", config),
		Check: func(buildCommand *exec.Cmd, logfile string) error {
			if err := checkBuildSucceeded(buildCommand, logfile); err != nil {
				return err
			}
			if err := checkSourceVM(acc, sourceName, importImageName); err != nil {
				return err
			}
			return checkLibraryImageGone(acc, resources, acc.SupervisorImportLocation, importImageName)
		},
	}
	acctest.TestPlugin(t, testCase)
}
